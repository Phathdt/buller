# ADR-001: Introduce Edge Gateway for LLM and MCP Integration

- **Status:** Proposed
- **Date:** 2026-12-12
- **Decision Owners:** Vyrak Engineering
- **Scope:** Edge Gateway, LLM Gateway, MCP Gateway

## 1. Context

Vyrak currently consists of three primary components:

### Control Plane
- Exposes REST APIs.
- Manages jobs and job lifecycle.
- Uses PostgreSQL as the primary data store.
- Coordinates job assignment and execution.

### Runner
- Claims available jobs from the Control Plane.
- Executes jobs through a pluggable backend.
- Manages the execution lifecycle.

### Backend Interface
- Provides an abstraction for environment-specific execution.
- Allows different execution backends to be implemented without changing the core Runner.
- Encapsulates environment-specific provisioning and execution details.

As Vyrak evolves toward AI-powered software development workflows, jobs will need to interact with external AI model providers and tools.

Examples include:

- Calling LLM providers such as Anthropic, OpenAI, and other compatible providers.
- Accessing external tools through MCP servers.
- Integrating with GitHub, Jira, Slack, databases, and custom internal services.
- Applying organization-level and project-level access policies.
- Tracking usage, costs, and tool execution activity.

Allowing each execution environment to communicate directly with external providers introduces several problems:

1. Provider credentials must be distributed to execution environments.
2. Different runtimes need to implement provider-specific integrations.
3. Provider access policies become difficult to enforce consistently.
4. Usage tracking and cost attribution become fragmented.
5. Network access from execution environments becomes harder to control.
6. Adding or changing providers may require changes to execution images or runtime implementations.

Vyrak therefore needs a centralized integration layer between execution environments and external providers.

## 2. Decision

Introduce a new component named **Edge Gateway**.

Edge Gateway acts as the centralized entry point for all external LLM and MCP interactions initiated by Vyrak job executions.

It consists of two logical modules:

- **LLM Gateway:** Handles LLM API requests, provider routing, authentication, and usage tracking.
- **MCP Gateway:** Exposes MCP tools to execution environments and forwards tool requests to configured MCP providers.

Both modules will initially be implemented and deployed as a single Edge Gateway service.

The two modules must maintain independent internal boundaries so they can be scaled or extracted into separate services in the future.

### 2.1 High-level architecture

```mermaid
flowchart TB
    subgraph CP["Control Plane"]
        API["REST API"]
        JM["Job Management"]
        DB[("PostgreSQL")]
        API --> JM
        JM --> DB
    end

    subgraph RUN["Runner"]
        RC["Job Claiming"]
        BI["Backend Interface"]
        RC --> BI
    end

    subgraph EXEC["Execution Environment"]
        AG["Agent / Job Process"]
    end

    subgraph EDGE["Edge Gateway"]
        direction TB
        AUTH["Authentication & Authorization"]
        LLM["LLM Gateway"]
        MCP["MCP Gateway"]
        CRED["Credential Resolution"]
        AUDIT["Usage & Audit"]
        AUTH --> LLM
        AUTH --> MCP
        LLM --> CRED
        MCP --> CRED
        LLM --> AUDIT
        MCP --> AUDIT
    end

    subgraph EXT["External Providers"]
        LLMPS["LLM Providers"]
        MCPS["MCP Providers"]
    end

    CP --> RUN
    RUN --> EXEC
    AG -->|"LLM API"| LLM
    AG -->|"MCP Protocol"| MCP
    LLM --> LLMPS
    MCP --> MCPS
    RUN -. "Execution identity / configuration" .-> AG
```

### 2.2 Component responsibilities

#### Control Plane

Remains the system of record for Vyrak's core business entities and job lifecycle.

Responsibilities:

- Manage organizations, projects, and jobs.
- Manage provider configurations and project-level integrations.
- Define which integrations are available to a job.
- Issue short-lived execution tokens when dispatching jobs, encoding the allowed providers and scoped identity into each token.
- Persist configuration and policy metadata in PostgreSQL.

The Control Plane does not proxy LLM requests or MCP tool calls.

The Control Plane must not be on the critical path of individual LLM or MCP requests at runtime. Configuration consumed by Edge Gateway is delivered through token claims and periodic sync, not through per-request lookups.

#### Runner

Remains responsible for job execution orchestration.

Responsibilities:

- Claim jobs.
- Select and invoke the appropriate execution backend.
- Provision the execution environment.
- Supply the Edge Gateway endpoint URL and a short-lived execution token to the workload at startup.
- Track execution state and report results to the Control Plane.

The Runner must not contain provider-specific LLM or MCP integration logic.

The Runner must not receive or distribute long-lived provider credentials.

#### Backend Interface

Remains responsible for environment-specific execution.

Examples of potential implementations:

- Local process execution.
- Docker container execution.
- Kubernetes Job execution.
- Remote execution environments.

The Backend Interface is not responsible for implementing LLM or MCP protocols.

It only needs to make the Edge Gateway endpoint and the execution token available to the workload as environment variables.

#### Edge Gateway

Acts as the data plane for all external provider connectivity. It is autonomous at runtime and does not call back to the Control Plane on the hot path.

Responsibilities:

- Validate and authenticate execution tokens.
- Resolve authorization from token claims without a runtime Control Plane call.
- Route LLM requests to configured providers.
- Expose MCP tools through a centralized MCP endpoint.
- Resolve provider credentials from its own credential store.
- Enforce provider and tool-level authorization.
- Apply rate limits and request timeouts.
- Record usage, cost metadata, and audit events.
- Normalize provider errors where appropriate.
- Periodically sync provider configuration from the Control Plane and cache it locally (Redis or in-memory).

Edge Gateway must not own job scheduling, job lifecycle, or execution environment provisioning.

Edge Gateway must not become a second source of truth for organizations, projects, or jobs. Configuration sync is read-only from the Control Plane.

### 2.3 LLM Gateway

LLM Gateway provides a centralized API endpoint for LLM requests.

Its responsibilities include:

- Support a compatible LLM API interface.
- Route requests to configured model providers.
- Resolve provider credentials internally.
- Support model aliases and provider selection.
- Enforce request and token limits where available.
- Capture usage metadata.
- Record provider latency, errors, and token consumption.
- Propagate cancellation and enforce request timeouts.

The execution environment should communicate with Edge Gateway instead of calling Anthropic, OpenAI, or other providers directly.

Example logical request flow:

```text
Agent Runtime
    |
    | LLM API Request
    v
Edge Gateway / LLM Gateway
    |
    | Authenticate execution identity
    | Resolve model configuration
    | Resolve provider credential
    | Apply policy
    v
LLM Provider
    |
    v
Edge Gateway
    |
    v
Agent Runtime
```

The gateway should preserve streaming behavior when supported by the upstream provider.

Provider-specific request and response handling should be isolated behind provider adapters.

### 2.4 MCP Gateway

MCP Gateway provides a centralized MCP Server endpoint to execution environments.

It acts as:

- An MCP Server from the execution environment's perspective.
- An MCP Client when connecting to upstream MCP providers.

Initial protocol scope:

- MCP initialization and capability negotiation.
- `tools/list`.
- `tools/call`.
- Notifications and error handling required by the selected protocol transport.
- Streamable HTTP transport.

Resources, Prompts, Sampling, and other optional MCP capabilities are outside the initial scope.

The execution environment connects to one logical MCP endpoint rather than managing individual MCP server connections.

Example:

```text
Agent Runtime
    |
    | MCP Streamable HTTP
    v
Edge Gateway / MCP Gateway
    |
    | Resolve tool namespace
    | Authenticate execution identity
    | Authorize tool call
    | Resolve provider credential
    v
Upstream MCP Provider
    |
    v
Edge Gateway
    |
    v
Agent Runtime
```

Tools exposed to an execution environment must be restricted to the integrations and permissions granted to its job.

A tool namespace should include the configured provider alias to avoid naming collisions.

Example:

```text
github__create_pull_request
github__get_file_contents
jira__create_issue
slack__send_message
```

The gateway maps the public tool name to the corresponding upstream provider and tool name.

### 2.5 LLM Gateway implementation approach

LLM Gateway is implemented as a thin reverse proxy in Go, not as a separate process or external proxy service.

The core request path is:

1. Receive OpenAI-compatible request from execution environment.
2. Validate execution token; extract `allowed_providers` and `tool_permissions` claims.
3. Resolve provider and model from model alias config (loaded from local cache).
4. Swap the `Authorization` header for the provider credential held inside Edge Gateway.
5. Rewrite the upstream base URL to the target provider.
6. Stream the response back using `net/http` with chunked transfer; do not buffer.
7. Record usage metadata from the response.

Keeping this in-process means the enforcement layer (token validation, `allowed_providers` check, audit logging) shares the same code path as the proxying, with no additional network hop between them.

#### Streaming

Streaming is two-hop: container → Edge Gateway → LLM provider. Each hop is a live SSE connection; chunks are flushed downstream as they arrive and are never buffered in full.

```
Container ──SSE──> Edge Gateway ──SSE──> LLM Provider
          <──SSE──              <──SSE──
```

Implementation notes:

- The HTTP server must not set a write timeout on streaming connections. The Control Plane already does this (`WriteTimeout: 0`); Edge Gateway must follow the same config.
- Fiber v3 wraps fasthttp, which buffers responses by default. The streaming handler must bypass this by using `c.Context().Response.SetBodyStreamWriter()` or by mounting a raw `net/http` handler for the LLM proxy path.
- `httputil.ReverseProxy` propagates cancellation automatically via `request.Context()`: if the container drops the connection mid-stream, the upstream request to the LLM provider is cancelled, stopping token consumption immediately.

#### Libraries

| Concern | Library | Notes |
|---|---|---|
| HTTP reverse proxy + streaming | `net/http` stdlib `httputil.ReverseProxy` | Handles SSE, chunked transfer, cancellation propagation natively |
| JWT validation | `github.com/golang-jwt/jwt/v5` | Widely used, well-maintained; parses and validates HS256/RS256 tokens |
| Anthropic API client | `github.com/anthropics/anthropic-sdk-go` | Official Go SDK; supports `BaseURL` override for compatible endpoints |
| OpenAI API client | `github.com/sashabaranov/go-openai` | De-facto standard Go client; supports `BaseURL` override for compatible endpoints |
| Rate limiting | `golang.org/x/time/rate` | stdlib-adjacent token bucket; already an indirect dependency via `golang.org/x/time` |

Both SDKs support a configurable `BaseURL`. Provider config in Edge Gateway stores a `base_url` field alongside the credential. When `base_url` is set, the SDK directs all requests there instead of the default upstream. This allows routing through any OpenAI-compatible endpoint (such as 9router) without a separate adapter — the same Anthropic or OpenAI SDK instance is used, only the base URL and credential differ.

Example provider config shape:

```text
provider:
  type: anthropic          # selects the SDK
  base_url: https://9router.example  # overrides default api.anthropic.com
  credential: <resolved from Edge Gateway credential store>
```

A provider with no `base_url` set uses the SDK default endpoint directly.

#### Why not LiteLLM Proxy

Using LiteLLM Proxy as the LLM backend was considered and rejected. LiteLLM covers provider adapters and model routing well, but the enforcement layer required by this ADR (token-based `allowed_providers`, `tool_permissions`, Vyrak audit log format, config sync from Control Plane) has no equivalent in LiteLLM. Adding it would require a wrapper service in front of LiteLLM, resulting in two services to operate with a glue layer of unclear ownership. See Alternative E in Section 6.

### 2.6 Deployment model

Initially, deploy Edge Gateway as a single service.

```text
edge-gateway/
├── cmd/
│   └── edge/
│       └── main.go
└── internal/
    ├── server/
    ├── auth/
    ├── security/
    ├── credentials/
    ├── sync/
    ├── llm/
    │   ├── gateway/
    │   ├── router/
    │   ├── providers/
    │   └── usage/
    ├── mcp/
    │   ├── gateway/
    │   ├── protocol/
    │   ├── registry/
    │   ├── routing/
    │   └── providers/
    ├── audit/
    └── telemetry/
```

LLM Gateway and MCP Gateway are separate bounded modules, not separate services at this stage.

This avoids introducing additional network hops, deployment complexity, and operational overhead before there is a demonstrated need for independent scaling.

The deployment boundary can be revisited when traffic, security requirements, or operational characteristics justify extraction.

## 3. Security Decisions

Security is a primary reason for introducing Edge Gateway.

### 3.1 Execution identity

Every execution environment must authenticate when accessing Edge Gateway using a short-lived token issued by the Control Plane at job dispatch time.

The token must be scoped to a specific execution context and include, at minimum:

- Organization ID.
- Project ID.
- Job or execution ID.
- List of allowed provider aliases for this execution.
- Tool permission level per provider (`read` by default; explicit `write` grant required for mutating operations).
- Expiration.
- Audience identifying Edge Gateway.
- Unique token identifier.

The allowed providers claim and tool permission level make the token self-contained for authorization. Edge Gateway validates both without calling back to the Control Plane on each request.

A token must not grant unrestricted access to all providers configured for an organization.

### 3.2 Provider credentials

Provider credentials must only be available to Edge Gateway.

Examples:

- Anthropic API keys.
- OpenAI API keys.
- GitHub tokens.
- Jira credentials.
- Custom MCP server credentials.

Credentials must not be injected into execution environments or exposed through MCP tool definitions.

The initial implementation may use encrypted credential storage or an external secret manager behind a credential resolver interface.

### 3.3 Authorization

Authorization must be evaluated at the gateway.

For MCP tool calls, the authorization chain should include:

1. Valid execution identity.
2. Organization-level integration availability.
3. Project-level provider binding.
4. Execution-level access grant.
5. Explicit tool-level permission.

Use default-deny behavior.

For LLM requests, enforce the allowed model/provider configuration and relevant usage limits associated with the execution context.

### 3.4 Network isolation

Execution environments should not have unrestricted direct access to external LLM and MCP providers.

Where the execution infrastructure supports it, restrict outbound network access so that provider traffic must pass through Edge Gateway.

Edge Gateway must validate upstream endpoints and protect against SSRF, private network access, and cloud metadata endpoint access.

### 3.5 Containment of hijacked executions

An agent runtime may read untrusted content (repository files, issue bodies, external pages) that carries injected instructions. The system must assume such content can instruct the runtime to read secrets, scan the filesystem, or exfiltrate data. Containment is enforced by infrastructure, not by trusting the model.

Measures:

- Execution containers must have no direct outbound internet access. All egress goes through Edge Gateway (enforced with container network policy, firewall rules, or an egress proxy).
- Edge Gateway enforces an allowlist of permitted upstream endpoints per execution context. Requests to endpoints outside the allowlist are rejected at the network layer, so exfiltration attempts such as posting data to an attacker-controlled domain cannot leave the execution boundary.
- Secrets must not exist as files inside the container. Provider credentials live only in Edge Gateway; execution tokens are injected as environment variables by the Runner; the container filesystem contains no `.env` files, private keys, or credential material to read.
- Tool permissions default to read-only. Write operations (`github__create_pull_request`, `slack__send_message`, destructive repository actions) require an explicit grant in the execution token.
- Edge Gateway records the full payload of every tool call. Unusual patterns (high request volume, unexpected tool arguments, calls to non-configured endpoints) are flagged for audit and can trigger rate-limit throttling.

Residual risk: if sensitive data ever enters an execution container, a hijacked runtime can embed it in LLM prompts or responses, which Edge Gateway cannot fully inspect. The primary mitigation is keeping secret material out of execution environments entirely, so there is nothing to exfiltrate.

## 4. Data Ownership

| Data | Owner |
|---|---|
| Organizations and projects | Control Plane |
| Jobs and job lifecycle | Control Plane |
| Execution state | Control Plane / Runner |
| Execution backend configuration | Runner / Backend Interface |
| Provider configuration | Control Plane (PostgreSQL) |
| Project integration bindings | Control Plane (PostgreSQL) |
| Provider credentials | Edge Gateway credential store |
| Runtime configuration cache | Edge Gateway (Redis or in-memory) |
| Provider routing | Edge Gateway |
| LLM usage metadata | Edge Gateway |
| MCP tool execution audit | Edge Gateway |
| Execution-scoped authorization | Encoded in token by Control Plane, enforced by Edge Gateway |

PostgreSQL remains the primary source of truth for persistent configuration and business data.

Edge Gateway maintains a local cache of provider configuration and project integration bindings, refreshed from the Control Plane periodically. This cache is a read-only copy, not an authoritative store. Provider credentials are held exclusively in Edge Gateway's own credential store and are never sourced from the Control Plane at request time.

The gateway must not become a second source of truth for organizations, projects, or jobs.

## 5. API and Protocol Boundaries

### Execution-facing interfaces

| Interface | Protocol | Purpose |
|---|---|---|
| LLM Gateway | HTTP, compatible LLM API | Model requests |
| MCP Gateway | MCP Streamable HTTP | Tool discovery and execution |

The execution environment receives the gateway URL and a single short-lived execution token from the Runner at job startup, injected as environment variables.

```text
EDGE_GATEWAY_URL=https://edge.vyrak.example
EDGE_JWT=<short-lived-execution-token>
```

Client libraries that require their own env var conventions (e.g. an SDK that reads `OPENAI_API_KEY`) map to `EDGE_JWT` at configuration time. The token value is the same; only the variable name differs per client. No separate token is issued for LLM vs MCP — both entry points validate the same JWT and derive authorization from the same claims.

The token encodes the execution identity and the list of allowed providers. Edge Gateway validates the token and resolves authorization from its claims. The Control Plane is not on the critical path of these requests.

### Control Plane-facing interfaces

The Control Plane owns and manages provider configuration and project integration bindings. These management APIs are exposed on the Control Plane, not on Edge Gateway.

```text
/api/v1/llm/providers
/api/v1/mcp/providers

/api/v1/projects/{project_id}/llm-bindings
/api/v1/projects/{project_id}/mcp-bindings
```

These are management APIs for administrative configuration. Edge Gateway periodically syncs this configuration into its local cache. The sync is read-only and unidirectional: Control Plane → Edge Gateway cache.

Edge Gateway must not modify Control Plane business entities.

## 6. Alternatives Considered

### Alternative A: Each execution environment connects directly to providers

**Rejected.**

Advantages:
- Simpler initial implementation.
- No centralized gateway required.

Disadvantages:
- Provider credentials must be distributed.
- Security policies are duplicated.
- Provider-specific integration logic leaks into runtimes.
- Usage tracking is fragmented.
- Network egress is harder to control.

### Alternative B: Separate LLM Gateway and MCP Gateway services

**Deferred.**

Advantages:
- Independent deployment and scaling.
- Stronger isolation between different workloads.
- Separate release cycles.

Disadvantages:
- More services to operate.
- Additional network hops.
- More complex authentication and configuration synchronization.
- Premature operational complexity.

This option may be reconsidered when independent scaling or security isolation becomes necessary.

### Alternative C: One centralized Edge Gateway with modular internal architecture

**Accepted.**

Advantages:
- Centralized provider access.
- Consistent authentication and authorization.
- Centralized credential handling.
- Unified usage and audit collection.
- Independent logical modules without premature service decomposition.

Disadvantages:
- Edge Gateway becomes a critical infrastructure dependency.
- Requires careful isolation between modules.
- Must be designed for availability and horizontal scaling.

### Alternative D: Management APIs on Edge Gateway, Control Plane calls Edge Gateway to register bindings

**Rejected.**

Advantages:
- Edge Gateway fully owns its configuration surface.

Disadvantages:
- Control Plane must know the Edge Gateway URL and call it to register bindings, introducing coupling in the wrong direction.
- Two independent services each managing parts of provider configuration makes the system harder to reason about.
- Configuration ownership is split from the system of record (PostgreSQL on Control Plane), creating two authoritative stores.

The preferred approach is to keep configuration ownership in the Control Plane and have Edge Gateway consume it as a cache (Alternative C with token-based runtime authorization).

### Alternative E: Use LiteLLM Proxy as the LLM backend

**Rejected.**

Advantages:
- Provider adapters (Anthropic, OpenAI, Gemini, Bedrock, and others) are available out of the box.
- Model routing, usage tracking, and virtual keys are built in.
- Reduces initial implementation time for Phase 2.

Disadvantages:
- LiteLLM is a Python service. Adding it introduces a second language runtime to operate alongside the Go service.
- The enforcement layer required by this ADR — token-based `allowed_providers` check, `tool_permissions` per provider, Vyrak-format audit log, config sync from Control Plane — has no equivalent in LiteLLM. It would need to be added as a wrapper service in front of LiteLLM.
- Two services (wrapper + LiteLLM) with a glue layer between them increases operational complexity and creates unclear ownership for the enforcement logic.
- LiteLLM's internal PostgreSQL and virtual key management would duplicate config already owned by the Control Plane.

The preferred approach is a thin Go reverse proxy within Edge Gateway using `net/http` stdlib and official provider SDKs. See Section 2.5 for the library selection.

## 7. Consequences

### Positive consequences

- Execution environments no longer need long-lived provider credentials.
- New LLM providers can be added without changing execution backends.
- MCP providers can be integrated centrally.
- Authorization and audit become consistent across executions.
- Provider usage and cost attribution become centralized.
- Runner and Backend Interface remain focused on execution orchestration.

### Negative consequences

- Edge Gateway becomes part of the critical execution path.
- Additional infrastructure and operational responsibilities are introduced.
- Gateway availability and throughput affect all executions using external providers.
- Streaming, cancellation, timeout, and connection management require careful implementation.
- Provider-specific protocol differences must be handled inside adapters.

### Operational requirements

Edge Gateway should eventually support:

- Horizontal scaling.
- Health and readiness endpoints.
- Request and connection timeouts.
- Streaming response handling.
- Cancellation propagation.
- Rate limiting.
- Circuit breaking.
- Structured logs and distributed tracing.
- Metrics for provider latency, errors, token usage, and tool execution.
- Graceful shutdown.

## 8. Implementation Plan

Implementation should be incremental. The first milestone should establish the gateway boundary and prove that an execution environment can use it without direct provider credentials.

### Phase 1: Edge Gateway Foundation

- Create the Edge Gateway service.
- Establish HTTP server and routing.
- Implement execution identity authentication.
- Define configuration loading and provider adapter interfaces.
- Add health and readiness endpoints.
- Add structured logging and basic telemetry.

**Acceptance criteria:**
- Edge Gateway can be deployed independently.
- An execution environment can authenticate successfully.
- Invalid or expired execution credentials are rejected.

### Phase 2: LLM Gateway

- Implement the initial LLM API compatibility layer.
- Add the first LLM provider adapter.
- Implement model routing.
- Implement streaming support.
- Resolve provider credentials inside Edge Gateway.
- Record request usage and provider errors.

**Acceptance criteria:**
- An execution environment can make LLM requests through Edge Gateway.
- No provider API key is exposed to the execution environment.
- Streaming responses work correctly.
- Usage metadata is recorded.

### Phase 3: MCP Gateway

- Implement MCP Streamable HTTP endpoint.
- Implement MCP server lifecycle and protocol handling.
- Connect to an upstream MCP provider.
- Implement `tools/list` and `tools/call`.
- Add provider alias and tool namespace mapping.
- Implement execution-scoped authorization.

**Acceptance criteria:**
- An execution environment can discover and call tools through one MCP endpoint.
- Upstream provider credentials remain inside Edge Gateway.
- Unauthorized tool calls are rejected.
- Multiple upstream providers can be exposed without changing the execution environment.

### Phase 4: Integration and Production Readiness

- Implement Control Plane management APIs for provider configuration and project bindings.
- Implement Edge Gateway config sync from Control Plane (periodic pull or push-on-change).
- Update Runner to issue short-lived execution tokens that encode allowed provider aliases at job dispatch.
- Add credential storage integration on Edge Gateway.
- Add audit and usage persistence.
- Add rate limiting and request limits.
- Add cancellation, timeout, and failure handling.
- Add network restrictions for execution environments.
- Load test concurrent LLM and MCP requests.

**Acceptance criteria:**
- Provider configuration is managed through Control Plane APIs and reflected in Edge Gateway without a service restart.
- Runner issues tokens containing the allowed provider list; Edge Gateway enforces it without calling the Control Plane at request time.
- Access is scoped to the correct organization, project, and execution.
- Gateway can handle concurrent executions without cross-tenant data leakage.
- Operational metrics and audit records are available.

## 9. Out of Scope

The following are explicitly excluded from the initial implementation:

- MCP marketplace.
- MCP Resources and Prompts.
- MCP Sampling.
- MCP Apps.
- Custom MCP protocol extensions.
- Dynamic tool generation.
- Per-execution gateway deployments.
- Separate LLM Gateway and MCP Gateway services.
- Full multi-provider model fallback orchestration.
- Billing and invoicing.

These features may be considered in future ADRs.

## 10. Final Decision Summary

Vyrak will introduce a centralized Edge Gateway as the integration boundary between execution environments and external AI capabilities.

Edge Gateway will initially be deployed as one service with two independent logical modules:

1. **LLM Gateway** — centralized model access and routing.
2. **MCP Gateway** — centralized tool discovery and execution.

Control Plane remains responsible for configuration and business-level access management. It issues short-lived execution tokens at job dispatch time that encode the allowed providers for that execution. Runner remains responsible for job orchestration and execution, and delivers the token and gateway URL to the workload at startup. Backend Interface remains responsible for environment-specific execution.

All provider credentials and external provider connections are managed inside Edge Gateway, not inside execution environments. Edge Gateway is autonomous at runtime: it validates tokens locally and resolves provider configuration from its own cache, so the Control Plane is not on the critical path of individual LLM or MCP requests.

This decision establishes a stable integration boundary while keeping the existing execution architecture simple and extensible.
