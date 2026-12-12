# Edge Gateway — Epics

Dựa trên [ADR-001](./adr/edge.md). Mỗi epic là một đơn vị công việc có thể deliver độc lập và verify được.

## Epic 1: Edge Gateway Foundation

**Mục tiêu:** Dựng service Edge Gateway chạy được độc lập, validate execution token, và sẵn sàng để các module LLM/MCP mount vào.

**Scope:**

- Tạo service Go tại `edge-gateway/` với cấu trúc thư mục theo ADR (cmd, internal/server, internal/auth, internal/telemetry).
- HTTP server với routing (Fiber hoặc net/http).
- JWT validation: verify chữ ký, kiểm tra `aud = "edge-gateway"`, `exp`, `jti`.
- Parse và expose các claims: `org_id`, `project_id`, `job_id`, `allowed_providers`, `tool_permissions`.
- `GET /health` và `GET /ready`.
- Structured logging (zerolog, nhất quán với Control Plane hiện tại).
- Basic telemetry: request count, latency histogram.
- Dockerfile và entry trong docker-compose.

**Acceptance criteria:**

- Service deploy được độc lập, không phụ thuộc Control Plane lúc start.
- Request có token hợp lệ → 200.
- Token hết hạn, sai `aud`, hoặc chữ ký sai → 401.
- `GET /health` trả về 200 ngay cả khi chưa có provider nào được configure.

---

## Epic 2: LLM Gateway

**Mục tiêu:** Execution environment gọi LLM qua Edge Gateway bằng OpenAI-compatible API, không có provider API key trong container.

**Scope:**

- `POST /v1/chat/completions` nhận request từ execution env.
- Provider adapter interface (`internal/llm/providers/`): tách biệt logic Anthropic, OpenAI để thêm provider mới không ảnh hưởng core.
- Adapter đầu tiên: Anthropic (Claude).
- Model alias routing (`internal/llm/router/`): map model alias trong request sang provider + model thực tế.
- Credential resolution nội bộ (`internal/credentials/`): load provider API key từ env/secret manager, không expose ra ngoài.
- Streaming support: proxy SSE / chunked transfer end-to-end từ provider về execution env.
- Cancellation propagation: khi client ngắt kết nối, cancel upstream request.
- Usage recording (`internal/llm/usage/`): token count, latency, provider errors.
- Enforce `allowed_providers` từ token: request đến provider không có trong claim → 403.

**Acceptance criteria:**

- Execution env gọi `POST /v1/chat/completions` với execution token → nhận response từ Anthropic.
- Container không có `ANTHROPIC_API_KEY` trong env — credential chỉ tồn tại trong Edge Gateway.
- Streaming response về đúng đến client.
- Request đến provider không được phép trong token → 403.
- Usage metadata (token count, latency) được ghi lại sau mỗi request.

---

## Epic 3: MCP Gateway

**Mục tiêu:** Execution environment discover và call MCP tools qua một endpoint duy nhất, không biết provider nào đứng sau.

**Scope:**

- `POST /mcp` — MCP Streamable HTTP endpoint.
- MCP server lifecycle: initialization, capability negotiation.
- `tools/list`: trả về danh sách tools được namespace theo format `{provider_alias}__{tool_name}`.
- `tools/call`: route đến upstream MCP provider tương ứng, forward kết quả về.
- Tool namespace registry (`internal/mcp/registry/`): map public tool name → provider + upstream tool name.
- MCP client adapters (`internal/mcp/providers/`): kết nối đến upstream MCP servers.
- Authorization từ token claims: enforce `allowed_providers` và `tool_permissions` (read/write) trên từng tool call.
- Notifications và error handling theo MCP spec.
- Provider đầu tiên: GitHub MCP server.

**Acceptance criteria:**

- `tools/list` trả về tools của tất cả providers được grant trong token, với namespace đúng.
- `tools/call` forward thành công đến upstream provider.
- Tool call đến provider không có trong `allowed_providers` → rejected.
- Write tool call (vd `github__create_pull_request`) khi token chỉ có `read` → rejected.
- Upstream provider credentials không xuất hiện trong response về execution env.
- Thêm upstream provider mới không yêu cầu thay đổi execution environment.

---

## Epic 4: Control Plane Integration & Token Issuance

**Mục tiêu:** Provider configuration được quản lý tập trung tại Control Plane; Runner issue token có đầy đủ claims; Edge Gateway sync config mà không cần restart.

**Scope:**

**Control Plane (service hiện tại):**

- Management APIs:
  - `GET/POST/PUT/DELETE /api/v1/llm/providers`
  - `GET/POST/PUT/DELETE /api/v1/mcp/providers`
  - `GET/POST/DELETE /api/v1/projects/{id}/llm-bindings`
  - `GET/POST/DELETE /api/v1/projects/{id}/mcp-bindings`
- Schema PostgreSQL cho provider config và project bindings.
- Token issuance: khi dispatch job, query project bindings và encode `allowed_providers`, `tool_permissions` vào JWT.

**Runner (service hiện tại):**

- Nhận execution token từ Control Plane khi claim job.
- Inject `LLM_BASE_URL`, `LLM_API_KEY`, `MCP_SERVER_URL`, `MCP_AUTH_TOKEN` vào container env tại startup.
- Không giữ hoặc log provider credentials.

**Edge Gateway:**

- Config sync module (`internal/sync/`): periodic pull provider config và project bindings từ Control Plane.
- Cache vào Redis hoặc in-memory — read-only copy, không authoritative.
- Reload cache mà không restart service.

**Acceptance criteria:**

- Admin tạo LLM provider qua Control Plane API → Edge Gateway nhận config sau tối đa 1 sync cycle, không cần restart.
- Runner dispatch job → token có `allowed_providers` đúng với project bindings.
- Edge Gateway enforce authorization từ token mà không gọi Control Plane tại request time.
- Control Plane down trong lúc job đang chạy → LLM/MCP requests vẫn được serve từ cached config.

---

## Epic 5: Execution Containment & Security Hardening

**Mục tiêu:** Giới hạn blast radius khi agent bị hijack (prompt injection, lệnh giả). Đảm bảo execution environment không thể exfiltrate data hoặc access secrets dù agent runtime bị compromise.

**Scope:**

**Network isolation:**

- Container không có direct outbound internet. Tất cả egress đi qua Edge Gateway proxy.
- Enforce bằng Docker network policy hoặc Kubernetes NetworkPolicy.
- Edge Gateway maintain allowlist upstream endpoints per execution context — request đến endpoint ngoài allowlist bị reject ở network layer.

**Edge Gateway:**

- SSRF protection: validate upstream URLs trước khi forward, block private IP ranges, cloud metadata endpoints (`169.254.169.254`).
- Rate limiting per execution token: throttle khi vượt ngưỡng request/token trong cửa sổ thời gian.
- Full audit log cho mọi tool call: timestamp, job_id, tool name, arguments, response status. Log được ghi vào `internal/audit/`.
- Anomaly detection cơ bản: flag khi có request burst bất thường hoặc argument patterns suspicious (vd path traversal trong tool args).

**Filesystem / secret hygiene (Backend Interface):**

- Container filesystem không chứa `.env` files, private keys, hoặc credential material.
- Secrets inject qua env vars từ Runner (không phải file mount).
- Mount filesystem read-only hoặc dùng tmpfs cho directories không cần write.

**Acceptance criteria:**

- Container cố gọi `curl https://external-domain.com` không qua Edge Gateway → connection refused (không có route).
- Edge Gateway nhận request đến endpoint ngoài allowlist → 403, event được audit log.
- Request burst vượt rate limit từ một job → throttled, alert được emit.
- Container filesystem không có `.env` file — `cat /root/.env` trả về file not found.
- Tool call argument chứa path traversal pattern → rejected và logged.

---

## Epic 6: Observability & Production Readiness

**Mục tiêu:** Edge Gateway sẵn sàng cho production traffic với đủ visibility để operate và debug.

**Scope:**

- Distributed tracing: trace ID propagation qua LLM requests và MCP tool calls, correlate với job_id.
- Metrics (Prometheus-compatible):
  - Provider latency (p50, p95, p99).
  - Token usage per provider per org.
  - Tool call count và error rate per provider.
  - Cache hit/miss rate cho config sync.
- Circuit breaker per upstream provider: open khi error rate vượt ngưỡng, half-open sau cooldown.
- Graceful shutdown: drain in-flight requests trước khi tắt.
- Request và connection timeouts có thể configure per provider.
- Horizontal scaling: stateless design, session state không giữ trong memory.
- Load test: verify throughput và isolation khi nhiều jobs chạy concurrent.

**Acceptance criteria:**

- Mỗi LLM/MCP request có trace ID correlate được với job_id trong log.
- Prometheus endpoint `/metrics` expose đủ metrics theo spec trên.
- Provider upstream down → circuit breaker open sau ngưỡng, jobs nhận error rõ ràng thay vì timeout treo.
- Graceful shutdown drain hết in-flight requests trong timeout window.
- Load test: N concurrent jobs không có cross-tenant data leak, latency p95 trong ngưỡng chấp nhận được.

---

## Thứ tự triển khai

```
Epic 1 (Foundation)
    └── Epic 2 (LLM Gateway)
    └── Epic 3 (MCP Gateway)
            └── Epic 4 (CP Integration & Token Issuance)   ← cần cả Epic 2 + 3 xong
                    └── Epic 5 (Containment & Security)
                    └── Epic 6 (Observability & Production)
```

Epic 2 và 3 có thể làm song song sau khi Epic 1 xong. Epic 5 và 6 có thể làm song song sau Epic 4.

---

## Out of scope (không thuộc các epics này)

- MCP Resources, Prompts, Sampling, Apps.
- Separate LLM Gateway và MCP Gateway services.
- Multi-provider model fallback orchestration.
- MCP Marketplace.
- Billing và invoicing.
