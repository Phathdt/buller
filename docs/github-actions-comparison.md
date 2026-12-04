# GitHub Actions vs Buller Feature Comparison

## Core Workflow Features

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **YAML syntax** | ✅ | ✅ | Buller follows GitHub Actions format |
| **Multi-job workflows** | ✅ | ✅ | With `needs:` dependency graph (Kahn's algorithm) |
| **Job-level `container:`** | ✅ | ✅ | Docker backend only |
| **Step-level `uses:` (actions)** | ✅ | ✅ | Docker, Node.js, and composite actions supported |
| **Expression engine** | ✅ `${{ }}` | ✅ `${{ }}` | `github.*`, `env.*`, `secrets.*`, `steps.*`, `needs.*`, `matrix.*` |
| **Conditional steps** | ✅ `if:` | ✅ `if:` | Boolean expressions with `success()`, `failure()`, `always()` |
| **Environment variables** | ✅ `env:` | ✅ `env:` | Job-level and step-level |
| **Secrets** | ✅ `secrets.*` | ✅ `secrets.*` | Workflow-level secrets in `EvalContext` |

## Step Types

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **`run:` shell steps** | ✅ | ✅ | `sh` shell in containers |
| **`uses:` Docker actions** | ✅ | ✅ | `docker://image` or `Dockerfile` |
| **`uses:` JavaScript actions** | ✅ | ✅ | Node.js runtime (action.yml `runs.using: node20`) |
| **`uses:` composite actions** | ✅ | ✅ | Multi-step shell script actions |
| **Local actions** | ✅ `./path` | ✅ `./path` and `./ext/*` | Buller has built-in `ext/` actions |
| **Remote actions** | ✅ `owner/repo@ref` | ✅ `owner/repo@ref` | Cloned to cache dir |
| **Action marketplace** | ✅ | ❌ | Buller uses explicit action refs only |

## Persistence & Artifacts

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **`$GITHUB_OUTPUT`** | ✅ | ✅ | Step outputs via file write |
| **`$GITHUB_ENV`** | ✅ | ✅ | Persist env vars across steps |
| **`$GITHUB_PATH`** | ❌ | ❌ | Not implemented yet |
| **`$GITHUB_STEP_SUMMARY`** | ✅ | ❌ | Not implemented |
| **Upload/download artifacts** | ✅ | ❌ | Not implemented |
| **Cache actions** | ✅ | ❌ | Not implemented |

## Built-in Actions

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **Checkout** | ✅ `actions/checkout` | ✅ `./ext/checkout` | Built-in composite action |
| **Setup Go** | ✅ `actions/setup-go` | ✅ `./ext/setup-go` | Downloads from go.dev, installs to `/usr/local/go` |
| **Setup Node** | ✅ `actions/setup-node` | ✅ `./ext/setup-node` | Downloads from nodejs.org, extracts to `/usr/local` |
| **Setup Python** | ✅ `actions/setup-python` | ❌ | Not implemented |
| **Cache** | ✅ `actions/cache` | ❌ | Not implemented |
| **Upload artifact** | ✅ `actions/upload-artifact` | ❌ | Not implemented |
| **Setup Claude Code** | ❌ | ✅ `./ext/setup-claude` | Buller-specific: install Claude CLI via npm |

## Advanced Features

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **Matrix builds** | ✅ | ✅ | `strategy.matrix` with multi-job expansion |
| **Concurrency groups** | ✅ | ❌ | Not implemented |
| **Reusable workflows** | ✅ | ❌ | Not implemented |
| **Service containers** | ✅ | ❌ | Not implemented (postgres, redis, etc.) |
| **Job outputs** | ✅ | ✅ | Via `needs.<job>.outputs.*` |
| **Timeout** | ✅ `timeout-minutes` | ✅ | Job-level timeout via database |
| **Continue on error** | ✅ `continue-on-error` | ❌ | Not implemented |
| **Retry on failure** | ❌ | ✅ | Automatic retry via `max_attempts` in job model |

## Triggers & Events

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **`on: push`** | ✅ | ❌ | Buller has no git hook integration |
| **`on: pull_request`** | ✅ | ❌ | Buller has no GitHub webhook integration |
| **`on: workflow_dispatch`** | ✅ | ✅ | Manual job submission via API/CLI |
| **`on: schedule` (cron)** | ✅ | ❌ | Not implemented |
| **Webhook events** | ✅ | ❌ | Buller is API-driven, not event-driven |

## Runner & Execution

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **Self-hosted runners** | ✅ | ✅ | Buller is self-hosted by design |
| **GitHub-hosted runners** | ✅ | ❌ | Buller requires your own infrastructure |
| **Runner groups** | ✅ | ❌ | Not implemented |
| **Job queuing** | ✅ | ✅ | PostgreSQL-backed queue with `LISTEN/NOTIFY` |
| **Concurrent jobs** | ✅ | ✅ | Multi-runner support |
| **Job labels/tags** | ✅ `runs-on` | ❌ | Buller has no runner selection yet |
| **Docker backend** | ✅ | ✅ | Containers per job |
| **Kubernetes backend** | ❌ | ⚠️ | Stub exists, not implemented |

## Security & Isolation

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **Secrets masking in logs** | ✅ | ❌ | Not implemented |
| **OIDC token** | ✅ | ❌ | Not implemented |
| **Environment protection rules** | ✅ | ❌ | Not implemented |
| **Required reviewers** | ✅ | ❌ | Not implemented |
| **Container resource limits** | ✅ | ✅ | CPU, memory, pids via Docker config |
| **Network isolation** | ✅ | ✅ | `network_mode: none` supported |

## Logging & Observability

| Feature | GitHub Actions | Buller | Notes |
|---------|---------------|---------|-------|
| **Real-time logs** | ✅ | ✅ | Streamed to database, flushed periodically |
| **Log groups** | ✅ `::group::` | ✅ `::group::` | Parsed but not rendered yet |
| **Annotations** | ✅ `::error::`, `::warning::` | ✅ | Parsed in log commands |
| **Job summaries** | ✅ | ❌ | Not implemented |
| **Metrics/analytics** | ✅ | ❌ | Not implemented |

## Comparison Summary

### Buller Strengths
- ✅ **Built-in runtime installation**: `ext/setup-go`, `ext/setup-node` install missing toolchains instead of requiring pre-baked images
- ✅ **Multi-job DAG with `needs:`**: Full dependency graph scheduling
- ✅ **PostgreSQL-backed queue**: LISTEN/NOTIFY for low-latency job dispatch
- ✅ **Automatic retries**: Job-level retry via `max_attempts`
- ✅ **Claude Code integration**: Built-in `ext/setup-claude` for AI-assisted CI
- ✅ **Self-hosted control**: No GitHub dependency

### Buller Gaps
- ❌ **No artifact storage**: Can't upload/download build artifacts between jobs
- ❌ **No cache actions**: No `actions/cache` equivalent
- ❌ **No service containers**: Can't run postgres/redis sidecars
- ❌ **No GitHub integration**: No push/PR triggers, no status checks
- ❌ **No secrets masking**: Secrets not redacted from logs
- ❌ **No reusable workflows**: Can't call workflows from workflows
- ❌ **Limited action ecosystem**: Only supports actions you explicitly reference

---

## Next Steps to Reach Feature Parity

1. **Artifact storage** — S3-backed upload/download actions
2. **Service containers** — Run postgres/redis as Docker sidecars
3. **`$GITHUB_PATH`** — Persist PATH across steps
4. **Cache actions** — Layer cache for dependencies
5. **Secrets masking** — Redact secret values from logs
6. **GitHub webhook integration** — Trigger jobs on push/PR events
7. **Runner labels** — Match jobs to runners by capability
