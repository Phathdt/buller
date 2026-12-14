# Configuration

## Environment Variables

### Backend Selection

**BULLER_BACKEND**

Controls job execution backend.
- `docker` (default): Local development with Docker containers
- `kubernetes`: Production with K8s pods (not yet implemented)

### Docker Backend Configuration

**BULLER_DOCKER_IMAGE**

Base image for job containers.

Default: `ubuntu:22.04`

**BULLER_DOCKER_CPUS**

CPU limit per job (float).

Default: `2.0`

**BULLER_DOCKER_MEMORY_GB**

Memory limit per job (GB).

Default: `2`

**BULLER_DOCKER_PIDS_LIMIT**

Max processes per job.

Default: `1024`

### Claude Agent Configuration

The `setup-claude` and `claude-interact` actions support flexible authentication schemes for different Claude API endpoints.

**Authentication Schemes:**

- `auth-scheme: x-api-key` (default) — Sets `ANTHROPIC_API_KEY` for standard Anthropic API
- `auth-scheme: bearer` — Sets `ANTHROPIC_AUTH_TOKEN` for proxy endpoints requiring Bearer token

**Example Usage:**

```yaml
steps:
  - uses: ./ext/setup-claude
    with:
      api-key: ${{ secrets.ANTHROPIC_API_KEY }}
      auth-scheme: x-api-key  # or bearer
      base-url: https://api.anthropic.com  # optional custom endpoint
```

See [ext/README.md](../ext/README.md) for complete action documentation.

### Edge Gateway — LLM Usage Metering

Edge Gateway records per-request token counts and cost to Postgres when `DATABASE_URL` is reachable. Without a reachable database it falls back to an in-memory recorder and logs a warning, so the binary still starts.

**DATABASE_URL**

Postgres connection string used by both the main server and the Edge command.

Default: `postgres://buller:buller_password@localhost:5432/buller?sslmode=disable`

Run migrations before starting:

```bash
make migrate
# or: goose -dir internal/database/migrations postgres "$DATABASE_URL" up
```

The migration `20261214000000_add_llm_usage_records.sql` creates the `llm_usage_records` table (columns: `id`, `job_id`, `org_id`, `provider`, `model`, `input_tokens`, `output_tokens`, `cache_write_tokens`, `cache_read_tokens`, `cost_usd`, `latency_ms`, `status_code`, `created_at`).

## Docker Requirements

### Local Development

```bash
# Ensure Docker is running
docker ps

# Start with docker-compose
docker-compose up
```

The socket is automatically mounted in `docker-compose.yml`.

### Security Considerations

⚠️ **IMPORTANT:** Docker socket access grants root-equivalent control of the host.

- Runner can create/destroy any containers
- Runner can mount any host paths
- Runner can access Docker networks
- Consider using rootless Docker
- Restrict runner network access
- Monitor resource usage

**Production Recommendation:** Use Kubernetes backend instead of Docker socket mount.

## Example docker-compose.yml

```yaml
runner:
  image: buller-runner:latest
  environment:
    BULLER_BACKEND: docker
    BULLER_DOCKER_IMAGE: ubuntu:22.04
    BULLER_DOCKER_CPUS: 2.0
    BULLER_DOCKER_MEMORY_GB: 2
  volumes:
    - /var/run/docker.sock:/var/run/docker.sock
    - /tmp/buller:/tmp/buller
```

## Platform-Specific Notes

**macOS (Docker Desktop):** Bind mounts may require different host paths due to VM layer.

**Linux:** Direct socket access, `/tmp/buller` works as-is.

**Windows:** Use WSL2 backend, adjust paths accordingly.
