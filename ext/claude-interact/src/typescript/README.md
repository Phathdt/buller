# Claude Interact (TypeScript)

Agent service behind `./ext/claude-interact`. One process = one conversation:
the message history is held in memory for the lifetime of the server.

## API

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/health` | Returns `{"status":"ok"}` |
| `POST` | `/message` | Body `{"message":"..."}`; returns `{"response":"...","tool_calls":[...],"stop_reason":"..."}` |

Invalid or empty messages return `400`; agent failures return `500`.

## Tools

The agent runs the Claude tool runner (`client.beta.messages.toolRunner`) with
`max_iterations: 10` and three workspace tools:

- `read_file` — read a UTF-8 file
- `write_file` — write a file (creates parent directories)
- `list_files` — list a directory

Tool paths are resolved against the workspace root; paths that escape it are
rejected. Every successful `write_file` emits an event on stdout:

```text
EVENT: {"type":"file_created","path":"plans/PRD.md"}
```

## Environment

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `8080` | HTTP listen port |
| `WORKSPACE_DIR` | `/workspace` | Root directory for file tools |
| `CLAUDE_MODEL` | `claude-opus-5-5` | Model id |
| `ANTHROPIC_API_KEY` / `ANTHROPIC_AUTH_TOKEN` | — | Anthropic credentials (read by the SDK) |
| `ANTHROPIC_BASE_URL` | — | Optional API base URL |

## Development

```bash
npm ci
npm test          # node:test via tsx
npm run typecheck
npm run build     # tsc -> dist/
PORT=8080 WORKSPACE_DIR=/tmp/workspace npm start
```
