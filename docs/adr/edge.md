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
- Create or authorize execution access grants.
- Persist configuration and policy metadata in PostgreSQL.

The Control Plane does not proxy LLM requests or MCP tool calls.

#### Runner

Remains responsible for job execution orchestration.

Responsibilities:

- Claim jobs.
- Select and invoke the appropriate execution backend.
- Provision the execution environment.
- Supply execution configuration and a scoped identity.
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

It only needs to make the Edge Gateway endpoint and execution identity available to the workload.

#### Edge Gateway

Owns external provider connectivity and access enforcement.

Responsibilities:

- Authenticate execution requests.
- Validate execution identity and access grants.
- Route LLM requests to configured providers.
- Expose MCP tools through a centralized MCP endpoint.
- Resolve provider credentials securely.
- Enforce provider and tool-level authorization.
- Apply rate limits and request timeouts.
- Record usage, cost metadata, and audit events.
- Normalize provider errors where appropriate.

Edge Gateway must not own job scheduling, job lifecycle, or execution environment provisioning.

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

### 2.5 Deployment model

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

Every execution environment must authenticate when accessing Edge Gateway.

The identity must be scoped to a specific execution context and include, at minimum:

- Organization ID.
- Project ID.
- Job or execution ID.
- Expiration.
- Audience identifying Edge Gateway.
- Unique token identifier.

Use short-lived credentials.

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

## 4. Data Ownership

| Data | Owner |
|---|---|
| Organizations and projects | Control Plane |
| Jobs and job lifecycle | Control Plane |
| Execution state | Control Plane / Runner |
| Execution backend configuration | Runner / Backend Interface |
| Provider configuration | Control Plane |
| Project integration bindings | Control Plane |
| Provider credentials | Credential storage / Credential Manager |
| Provider routing | Edge Gateway |
| LLM usage metadata | Edge Gateway |
| MCP tool execution audit | Edge Gateway |
| Execution-scoped authorization | Control Plane grants, enforced by Edge Gateway |

PostgreSQL remains the primary source of truth for persistent configuration and business data.

Edge Gateway may use Redis or another cache for runtime configuration, authorization grants, provider metadata, and rate limiting.

The gateway must not become a second source of truth for organizations, projects, or jobs.

## 5. API and Protocol Boundaries

### Execution-facing interfaces

| Interface | Protocol | Purpose |
|---|---|---|
| LLM Gateway | HTTP, compatible LLM API | Model requests |
| MCP Gateway | MCP Streamable HTTP | Tool discovery and execution |

The execution environment should receive the gateway URL and short-lived execution credentials through its runtime configuration.

Example:

```text
LLM_BASE_URL=https://edge.vyrak.example/v1
LLM_API_KEY=<short-lived-execution-token>

MCP_SERVER_URL=https://edge.vyrak.example/mcp
MCP_AUTH_TOKEN=<short-lived-execution-token>
```

The actual authentication mechanism may differ between LLM and MCP clients, but both must resolve to the same execution identity and authorization context.

### Control Plane-facing interfaces

Control Plane manages provider configuration and integration bindings through management APIs.

Potential API groups:

```text
/api/v1/llm/providers
/api/v1/mcp/providers

/api/v1/projects/{project_id}/llm-bindings
/api/v1/projects/{project_id}/mcp-bindings
```

These are management APIs, not execution-facing provider APIs.

The Edge Gateway should consume configuration through an explicitly defined integration boundary. It should not directly modify Control Plane business entities.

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

- Integrate Edge Gateway configuration with Control Plane.
- Implement project-level provider bindings.
- Add credential storage integration.
- Add audit and usage persistence.
- Add rate limiting and request limits.
- Add cancellation, timeout, and failure handling.
- Add network restrictions for execution environments.
- Load test concurrent LLM and MCP requests.

**Acceptance criteria:**
- Provider configuration is managed centrally.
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

Control Plane remains responsible for configuration and business-level access management. Runner remains responsible for job orchestration and execution. Backend Interface remains responsible for environment-specific execution.

All provider credentials and external provider connections are managed inside Edge Gateway, not inside execution environments.

This decision establishes a stable integration boundary while keeping the existing execution architecture simple and extensible.
