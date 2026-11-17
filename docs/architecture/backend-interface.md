# Backend Interface Architecture

## Overview

Buller supports pluggable execution backends via the Backend interface. This enables different execution environments without changing worker logic.

## Current Backends

### DockerBackend

Execute jobs in isolated Docker containers (local development).

**Features:**
- Socket-mounted Docker daemon
- One container per job
- `docker exec` per step
- Resource limits: 2 CPUs, 2GB RAM, 1024 PIDs (configurable)
- Security: CapDrop ALL, no-new-privileges, seccomp
- Per-job bridge network
- Bind-mounted workspace at /workspace

### KubernetesBackend (Future - Production)

Execute jobs in Kubernetes pods (not yet implemented).

**Planned features:**
- Pod per job
- Agent container runs steps
- emptyDir workspace
- K8s resource limits

## Backend Interface

```go
type Backend interface {
    Execute(ctx context.Context, job *models.Job, workflow *models.Workflow) error
    Name() string
    Close() error
}
```

## Shared Components

### steps/executor.go

Step sequencing logic shared by all backends:
- Runs steps in order
- Merges environment variables
- Handles errors and early exit
- Uses StepRunner for backend-specific execution

### steps/logger.go

Log streaming shared by all backends:
- No line length limit (fixes 64KB Scanner bug)
- Independent flush ticker (1s interval)
- Batch-based efficiency
- Thread-safe

## Adding a New Backend

1. Create package `internal/runner/backend/{name}/`
2. Implement Backend interface
3. Implement StepRunner interface
4. Register in backend factory
5. Add configuration to Config struct
6. Write tests
7. Update documentation

## Bug Fixes Implemented

**Bug #1 - 64KB Scanner Limit:** Used bufio.Reader.ReadString instead of Scanner

**Bug #2 - Flush Cadence:** Ticker runs in separate goroutine

**Bug #3 - Cleanup Context:** Uses context.Background() for cleanup operations
