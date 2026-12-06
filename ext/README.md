# Built-in Extensions

This directory contains built-in actions compatible with GitHub Actions, running locally without requiring network access or GitHub tokens.

## Available Actions

### ext/checkout

Clone git repository into workspace.

**Inputs:**
- `repository` — Git URL or shorthand `owner/repo` (default: `$GITHUB_REPOSITORY`)
- `ref` — Branch, tag or SHA (default: `$GITHUB_REF`)
- `path` — Relative path in workspace (default: `.`)

**Example:**
```yaml
steps:
  - uses: ./ext/checkout
    with:
      repository: https://github.com/Phathdt/buller.git
      ref: main
```

**Requirements:** Container must have `git` binary.

---

### ext/setup-go

Verify Go toolchain and check version.

**Inputs:**
- `go-version` — Expected Go version like `"1.23"` (optional)

**Outputs:**
- `go-version` — Actual Go version from container

**Example:**
```yaml
steps:
  - uses: ./ext/setup-go
    with:
      go-version: "1.23"
```

**Requirements:** Container must have `go` binary (use image `golang:*`).

---

### ext/setup-node

Verify Node.js toolchain and check version.

**Inputs:**
- `node-version` — Expected Node version like `"20"` (optional)

**Outputs:**
- `node-version` — Actual Node version from container

**Example:**
```yaml
steps:
  - uses: ./ext/setup-node
    with:
      node-version: "20"
```

**Requirements:** Container must have `node` binary (use image `node:*`).

---

### ext/setup-claude

Install Claude Code CLI and configure API credentials.

**Inputs:**
- `version` — Claude Code version like `"latest"` or `"1.0.0"` (default: `latest`)
- `api-key` — Anthropic API key or token (optional)
- `base-url` — Custom API base URL (optional)
- `auth-scheme` — `x-api-key` (default) sets `ANTHROPIC_API_KEY`, `bearer` sets `ANTHROPIC_AUTH_TOKEN`

**Outputs:**
- `claude-version` — Installed Claude Code version

**Example:**
```yaml
steps:
  - uses: ./ext/setup-node
    with:
      node-version: "22"

  - uses: ./ext/setup-claude
    with:
      api-key: ${{ secrets.ANTHROPIC_API_KEY }}
      version: latest
```

**Authentication Schemes:**
- `x-api-key` (default) — Standard Anthropic API key → `ANTHROPIC_API_KEY`
- `bearer` — Bearer token for proxy endpoints → `ANTHROPIC_AUTH_TOKEN`

Credentials are exported to `$GITHUB_ENV` so subsequent steps inherit them.

**Requirements:** Node.js + pnpm.

---

### ext/claude-interact

Run Claude agent service (TypeScript) inside the job container. Service uses `@anthropic-ai/claude-agent-sdk` (built-in harness and tools like Claude Code CLI), automatically persists conversation and resumes session via `session_id`. Action builds source at `ext/claude-interact/src/typescript`, starts server in background and exports `AGENT_PID`, `AGENT_PORT`, `AGENT_URL`, `AGENT_MODE` to `$GITHUB_ENV`.

**Inputs:**
- `mode` — `interactive` or `autonomous` (required)
- `language` — `typescript` (default: `typescript`)
- `api-key` — Anthropic API key or token (optional, falls back to env)
- `base-url` — Custom API base URL (optional, falls back to env)
- `auth-scheme` — `x-api-key` (default) sets `ANTHROPIC_API_KEY`, `bearer` sets `ANTHROPIC_AUTH_TOKEN`
- `model` — Model id (default: `claude-opus-5-5`)
- `port` — Port the server listens on (default: `8080`)

**Example:**
```yaml
steps:
  - uses: ./ext/setup-node
    with:
      node-version: "22"

  - uses: ./ext/claude-interact
    with:
      mode: interactive
      api-key: ${{ secrets.ANTHROPIC_API_KEY }}

  - name: Ask Claude
    run: |
      curl -sS -X POST "$AGENT_URL/message" \
        -H 'content-type: application/json' \
        -d '{"message":"Analyze README and create plans/PRD.md"}'
```

Server logs and events `EVENT: {...}` are written to `$GITHUB_WORKSPACE/.claude-interact.log`.

**Requirements:** Node.js + pnpm. Action automatically runs `pnpm install --frozen-lockfile` and `pnpm run build` before starting server.

---

## How It Works

1. User writes `uses: ./ext/<name>` in workflow YAML
2. Action resolver detects local path → loads `ext/<name>/action.yml`
3. Composite action runner executes steps in `runs.steps`
4. Inputs map to env vars `INPUT_<KEY>` (uppercase)
5. Outputs write to `$GITHUB_OUTPUT` file

## Writing New Extensions

Each extension needs:

1. **action.yml** — metadata file following GitHub Actions schema:
   ```yaml
   name: My Action
   description: What it does
   inputs:
     my-input:
       description: Input description
       required: false
       default: ""
   outputs:
     my-output:
       description: Output description
       value: ${{ steps.stepid.outputs.my-output }}
   runs:
     using: composite
     steps:
       - id: stepid
         shell: sh
         run: |
           echo "my-output=value" >> "$GITHUB_OUTPUT"
   ```

2. **Shell script logic** — inline in `run:` or external script
3. **Input access** — read from env vars `INPUT_<KEY>` (uppercase, dashes → underscores)
4. **Output writing** — write `key=value` to `$GITHUB_OUTPUT`

## Available Context

Each step in composite action has these env vars:

- `GITHUB_WORKSPACE` — `/workspace` (container path)
- `GITHUB_OUTPUT` — File path to write outputs
- `GITHUB_REPOSITORY` — `owner/repo` or git URL (if set)
- `GITHUB_SHA` — Commit SHA (if set)
- `GITHUB_REF` — `refs/heads/branch` or `refs/tags/tag` (if set)
- `INPUT_<KEY>` — Inputs from `with:` (uppercase, kebab-case → SNAKE_CASE)

## Testing

Test an extension:

```bash
# Enqueue demo workflow
./scripts/enqueue-run.sh scripts/builtin-ext-demo.yml

# Watch logs
curl http://localhost:8080/api/runs/<run-id>/logs
```

Or unit test action.yml parsing:

```go
// internal/action/builtin_actions_test.go
func TestParseActionYAML_MyAction(t *testing.T) {
    action, err := action.ParseActionYAML("../../ext/my-action/action.yml")
    assert.NoError(t, err)
    assert.Equal(t, "composite", string(action.Runs.Using))
    assert.Contains(t, action.Inputs, "my-input")
}
```
