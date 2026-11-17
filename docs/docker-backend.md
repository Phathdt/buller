# Docker Backend

## Architecture

The Docker backend executes jobs in isolated containers:

```
Runner Container → Docker API → Job Container
                                   ├─ /workspace (bind mount)
                                   ├─ Bridge network (per-job)
                                   └─ Steps via docker exec
```

## Container Lifecycle

1. **Workspace:** `/tmp/buller/jobs/{jobID}` on host
2. **Network:** Create bridge `buller-job-{jobID}`
3. **Container:** Create with security + resource limits
4. **Start:** Container runs in background
5. **Steps:** Each via `docker exec /bin/sh -c`
6. **Cleanup:** Stop → Remove → Cleanup workspace

## Resource Limits

**CPU:** Default 2.0 CPUs (configurable via `BULLER_DOCKER_CPUS`)

**Memory:** Default 2GB (configurable via `BULLER_DOCKER_MEMORY_GB`)

**PIDs:** Default 1024 processes (configurable via `BULLER_DOCKER_PIDS_LIMIT`)

Enforced via cgroups. Memory OOM kills container if exceeded.

## Security

**Capabilities:** Dropped ALL - no privileged operations

**Privilege escalation:** `no-new-privileges` prevents setuid abuse

**Seccomp:** Default profile blocks dangerous syscalls

**Network:** Per-job isolation via bridge networks

## Log Streaming

1. Attach to exec with stdout/stderr
2. Demux streams via `stdcopy.StdCopy()`
3. Stream to LogStreamer (no line length limit)
4. Flush every 1s regardless of output

## Cleanup

**Normal:** After success/failure, removes container, network, workspace

**Timeout:** Uses `context.Background()` to avoid cancellation (Bug #3 fix)

**Stale:** On startup, removes orphaned containers from this runner only

## Troubleshooting

**Container not starting:**
```bash
docker ps -a | grep buller
docker logs <container-id>
```

**Logs not appearing:** Check flush timing (should be <1s)

**Resource limits not working:**
```bash
docker inspect <container-id> | jq '.HostConfig.Resources'
```

**Cleanup failures:** Check Docker daemon logs, disk space
