# Buller - Job Queue System

POC job queue system tương tự GitHub Actions với Control Plane API, Runner workers, và React Web UI.

## Architecture

Buller uses a pluggable backend architecture for job execution:

- **Control Plane:** REST API, job management, PostgreSQL database
- **Runner:** Claims jobs, executes via pluggable backend
- **Backend Interface:** Environment-specific execution
  - **DockerBackend:** Isolated containers (local dev) - *implemented*
  - **KubernetesBackend:** K8s pods (production) - *planned*

### Docker Backend (Local Development)

Jobs run in isolated Docker containers with:
- Resource limits (CPU, memory, process count)
- Security boundaries (no capabilities, no privilege escalation)
- Per-job network isolation
- Ephemeral workspace

See [docs/docker-backend.md](docs/docker-backend.md) for details.

### Kubernetes Backend (Production)

Coming soon. Will execute jobs in Kubernetes pods with native K8s resource management.

### System Flow

```
┌─────────────┐        ┌─────────────────┐
│   curl      │        │   React Web UI  │
│ (enqueue)   │        │  (view logs)    │
└──────┬──────┘        └────────┬────────┘
       │                        │
       │ POST /api/jobs         │ GET /api/jobs, SSE /api/jobs/:id/logs/stream
       │                        │
       ▼                        ▼
┌──────────────────────────────────────────┐
│         Control Plane (Fiber API)        │
│  - Job enqueue with env vars             │
│  - Job status queries                    │
│  - Real-time log streaming (SSE)         │
└────────────┬─────────────────────────────┘
             │
             │ PostgreSQL
             ▼
┌──────────────────────────────────────────┐
│           PostgreSQL                     │
│  - jobs table (SKIP LOCKED claiming)     │
│  - job_logs table (per step)             │
│  - LISTEN/NOTIFY for instant wake-up     │
└────────────┬─────────────────────────────┘
             │
             ▼
┌──────────────────────────────────────────┐
│     Runner Workers (3 instances)         │
│  - Auto-generated UUID                   │
│  - Pull jobs with atomic claiming        │
│  - Execute via Backend interface         │
│  - Heartbeat lease renewal (30s)         │
│  - 6-hour timeout                        │
└──────────────────────────────────────────┘
             │
             ▼
┌──────────────────────────────────────────┐
│       Docker Backend (per job)           │
│  - Isolated container                    │
│  - Resource limits (CPU/RAM/PIDs)        │
│  - Security constraints (no caps)        │
│  - Per-job network                       │
└──────────────────────────────────────────┘
```

## Quick Start

### Docker Compose (Recommended)

Start all services (PostgreSQL + Control Plane + 3 Runners + Web UI):

```bash
docker-compose up -d
```

Enqueue a job:

```bash
curl -X POST http://localhost:8080/api/jobs \
  -H "Content-Type: application/json" \
  -d '{
    "name": "hello-world",
    "workflow_yaml": "name: Hello\njobs:\n  main:\n    steps:\n      - name: Say Hello\n        run: echo \"Hello, World!\"\n      - name: Show Date\n        run: date",
    "env_vars": {
      "MESSAGE": "Hello from Buller!"
    }
  }'
```

View jobs in Web UI:
```bash
open http://localhost:3000
```

View logs:
```bash
docker-compose logs -f runner-1
```

Stop all services:
```bash
docker-compose down
```

### Local Development

**1. Start PostgreSQL:**
```bash
docker-compose up -d postgres
```

**2. Run migrations:**
```bash
export DATABASE_URL="postgres://buller:buller_password@localhost:5432/buller?sslmode=disable"
make migrate
```

**3. Start Control Plane:**
```bash
# Terminal 1
make run-control
# Listening on :8080
```

**4. Start Runners:**
```bash
# Terminal 2
make run-runner
# Runner runner-abc12345 started

# Terminal 3
make run-runner
# Runner runner-def45678 started

# Terminal 4
make run-runner
# Runner runner-ghi90123 started
```

**5. Start Web UI:**
```bash
# Terminal 5
cd web
npm install
npm run dev
# Running on http://localhost:5173
```

**6. Enqueue a job:**
```bash
# Terminal 6
curl -X POST http://localhost:8080/api/jobs \
  -H "Content-Type: application/json" \
  -d @- <<EOF
{
  "name": "multi-step-build",
  "workflow_yaml": "$(cat examples/multi-step.yaml)",
  "env_vars": {
    "REPO_URL": "https://github.com/example/repo",
    "BUILD_ENV": "production"
  }
}
EOF
```

## API Endpoints

### Enqueue Job
```bash
POST /api/jobs
Content-Type: application/json

{
  "name": "job-name",
  "workflow_yaml": "...",
  "labels": ["linux"],
  "env_vars": {
    "KEY": "value"
  },
  "priority": 0,
  "max_attempts": 3,
  "timeout_seconds": 21600
}
```

### Get Job
```bash
GET /api/jobs/:id
```

### List Jobs
```bash
GET /api/jobs?status=queued&limit=10&offset=0
```

### Get Logs
```bash
GET /api/jobs/:id/logs
```

### Stream Logs (SSE)
```bash
GET /api/jobs/:id/logs/stream
```

## YAML Workflow Format

```yaml
name: Build and Test

jobs:
  build:
    steps:
      - name: Checkout
        run: |
          echo "Cloning $REPO_URL"
          git clone $REPO_URL project

      - name: Build
        run: |
          cd project
          npm install
          npm run build

      - name: Test
        run: |
          cd project
          npm test
```

**Environment Variables:**
- Passed via API when enqueuing job
- Injected into each step's process environment
- Example: `$REPO_URL`, `$BUILD_ENV`, `$API_KEY`

## Features

### Control Plane
- ✅ REST API with CORS support
- ✅ Job enqueue with workflow YAML validation
- ✅ Atomic job claiming (SKIP LOCKED)
- ✅ Real-time log streaming via SSE
- ✅ PostgreSQL connection pooling
- ✅ Graceful shutdown

### Runner
- ✅ Auto-generated UUID runner ID
- ✅ LISTEN/NOTIFY for instant job notifications
- ✅ Job claiming with no conflicts
- ✅ YAML workflow parsing
- ✅ Environment variable injection
- ✅ Per-step log streaming
- ✅ Heartbeat lease renewal (30s)
- ✅ 6-hour job timeout
- ✅ Exponential backoff retry
- ✅ Graceful shutdown

### Web UI
- ✅ React 19 + TypeScript + TailwindCSS
- ✅ Jobs list with auto-refresh (2s)
- ✅ Status filters (queued, running, success, failure)
- ✅ Job detail page
- ✅ Real-time log viewer with SSE
- ✅ Logs grouped by step
- ✅ Color-coded stdout/stderr
- ✅ Responsive design

## Configuration

### Environment Variables

**Control Plane:**
- `DATABASE_URL` - PostgreSQL connection string (default: postgres://buller:buller_password@localhost:5432/buller?sslmode=disable)
- `PORT` - HTTP server port (default: 8080)

**Runner:**
- `DATABASE_URL` - PostgreSQL connection string
- `RUNNER_NAME` - Optional runner name prefix

## Development

### Initial Setup

For first-time setup, run:
```bash
make setup
```

This will:
- Install Go dependencies (goose, sqlc)
- Install git hooks (lefthook)
- Create `.env` file from template

**Note:** Lefthook will automatically check for large files (>1MB) on every commit and block them.

### Build
```bash
make build
```

### Run Tests
```bash
make test
```

### Format Code
```bash
make fmt
```

### Git Hooks

Install lefthook hooks:
```bash
make lefthook-install
```

Uninstall lefthook hooks:
```bash
make lefthook-uninstall
```

The pre-commit hook will prevent committing files larger than 1MB to keep the repository clean.

### Docker Build
```bash
make docker-build
```

## Project Structure

```
buller/
├── cmd/
│   ├── control-plane/     # API server entrypoint
│   └── runner/            # Worker entrypoint
├── internal/
│   ├── api/              # HTTP handlers, SSE, middleware
│   ├── config/           # Configuration loading
│   ├── database/         # PostgreSQL queries and migrations
│   ├── models/           # Job and workflow structs
│   └── runner/           # Worker, executor, heartbeat, parser
├── web/                  # React frontend
├── examples/             # Example YAML workflows
├── docker-compose.yml    # Full stack deployment
├── Dockerfile.control    # Control Plane image
├── Dockerfile.runner     # Runner image
├── Dockerfile.web        # Web UI image
└── Makefile             # Development commands
```

## Limitations (POC)

- No authentication/authorization
- Process isolation only (no containers)
- Single job per workflow (no parallel jobs)
- No job dependencies or DAG workflows
- No artifacts or caching
- No approval gates
- Environment variables stored in plain text

## Scaling

**Current Capacity (PostgreSQL only):**
- Throughput: ~50K jobs/hour
- Latency: 2-10ms job claim
- Concurrent runners: up to 100

**Future Scaling:**
- Stage 2: Add Redis (100K+ jobs/hour)
- Stage 3: Add RabbitMQ (1M+ jobs/hour)

## License

POC - Internal Use Only
