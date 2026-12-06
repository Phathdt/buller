# Claude Interact (TypeScript)

Agent service behind `./ext/claude-interact`, built on the
[Claude Agent SDK](https://platform.claude.com/docs/en/agent-sdk/overview)
(`@anthropic-ai/claude-agent-sdk`), which provides Claude Code's harness,
built-in tools and session management.

## API

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/health` | Returns `{"status":"ok"}` |
| `POST` | `/message` | Body `{"message":"..."}`; returns `{"response":"...","tool_calls":[...],"stop_reason":"...","session_id":"..."}` |

Invalid or empty messages return `400`; agent failures return `500`.

## Agent behavior

- Each HTTP turn calls the SDK's `query()` with `cwd` set to the workspace.
- The Agent SDK persists the session on disk; later turns resume it by
  `session_id`, so the service keeps no message history of its own.
- Built-in Claude Code tools are available (`Read`, `Write`, `Edit`, `Bash`,
  `Glob`, `Grep`, ...), with `maxTurns: 10`.
- The agent runs headless with `permissionMode: "bypassPermissions"` and
  `allowDangerouslySkipPermissions: true`; it does not wait for approvals.
- `settingSources: []` skips user/project/local settings and hooks so CI
  behavior is deterministic.
- `Write` tool calls emit an event on stdout with a workspace-relative path:

```text
EVENT: {"type":"file_created","path":"plans/PRD.md"}
```

## Environment

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `8080` | HTTP listen port |
| `WORKSPACE_DIR` | `/workspace` | Agent working directory |
| `CLAUDE_MODEL` | `claude-opus-5-5` | Model id |
| `ANTHROPIC_API_KEY` / `ANTHROPIC_AUTH_TOKEN` | — | Anthropic credentials (read by the CLI) |
| `ANTHROPIC_BASE_URL` | — | Optional API base URL |

## Development

```bash
pnpm install
pnpm test          # node:test via tsx
pnpm run typecheck
pnpm run build     # tsc -> dist/
PORT=8080 WORKSPACE_DIR=/tmp/workspace pnpm start
```
