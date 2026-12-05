# Built-in Extensions

Thư mục này chứa các built-in actions tương thích GitHub Actions, chạy local không cần network hay GitHub token.

## Available Actions

### ext/checkout

Clone git repository vào workspace.

**Inputs:**
- `repository` — Git URL hoặc shorthand `owner/repo` (mặc định: `$GITHUB_REPOSITORY`)
- `ref` — Branch, tag hoặc SHA (mặc định: `$GITHUB_REF`)
- `path` — Relative path trong workspace (mặc định: `.`)

**Example:**
```yaml
steps:
  - uses: ./ext/checkout
    with:
      repository: https://github.com/Phathdt/buller.git
      ref: main
```

**Requirements:** Container phải có `git` binary.

---

### ext/setup-go

Verify Go toolchain và check version.

**Inputs:**
- `go-version` — Expected Go version như `"1.23"` (optional)

**Outputs:**
- `go-version` — Actual Go version từ container

**Example:**
```yaml
steps:
  - uses: ./ext/setup-go
    with:
      go-version: "1.23"
```

**Requirements:** Container phải có `go` binary (dùng image `golang:*`).

---

### ext/setup-node

Verify Node.js toolchain và check version.

**Inputs:**
- `node-version` — Expected Node version như `"20"` (optional)

**Outputs:**
- `node-version` — Actual Node version từ container

**Example:**
```yaml
steps:
  - uses: ./ext/setup-node
    with:
      node-version: "20"
```

**Requirements:** Container phải có `node` binary (dùng image `node:*`).

---

### ext/claude-interact

Build source Go trong `src/go/` và chạy Claude Agent HTTP service như background
process trong container hiện tại (không spawn container mới).

**Inputs:**
- `mode` — `"interactive"` hoặc `"autonomous"` (bắt buộc)
- `language` — `"go"` (mặc định: `"go"`)

**Env sau khi chạy:**
- `AGENT_PID` — PID của background process
- `AGENT_PORT` — Port HTTP (mặc định: `8080`)
- `AGENT_MODE` — Mode đã truyền vào

**Endpoints:**
- `GET /health` → `{"status":"ok"}`
- `POST /message` với body `{"message":"..."}` → `{"response":"..."}`

**Example:**
```yaml
steps:
  - uses: ./ext/setup-go
    with:
      go-version: "1.26"
  - uses: ./ext/claude-interact
    with:
      mode: interactive
    env:
      ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}
  - run: curl -s http://127.0.0.1:$AGENT_PORT/health
```

Conversation state nằm in-memory trong process; một process phục vụ một
conversation. Khi `write_file` chạy thành công, service in ra stdout dòng
`EVENT: {"type":"file_created","path":"..."}` để worker bắt và upload artifact.

**Requirements:** Go 1.25+ trong container (dùng `ext/setup-go` nếu chưa có) và
`ANTHROPIC_API_KEY`.

---

## How It Works

1. User viết `uses: ./ext/<name>` trong workflow YAML
2. Action resolver nhận ra local path → load `ext/<name>/action.yml`
3. Composite action runner execute các steps trong `runs.steps`
4. Inputs map vào env vars `INPUT_<KEY>` (uppercase)
5. Outputs ghi vào `$GITHUB_OUTPUT` file

## Writing New Extensions

Mỗi extension cần:

1. **action.yml** — metadata file theo GitHub Actions schema:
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

2. **Shell script logic** — inline trong `run:` hoặc external script
3. **Input access** — đọc từ env vars `INPUT_<KEY>` (uppercase, dashes → underscores)
4. **Output writing** — ghi `key=value` vào `$GITHUB_OUTPUT`

## Available Context

Mỗi step trong composite action có các env vars:

- `GITHUB_WORKSPACE` — `/workspace` (container path)
- `GITHUB_OUTPUT` — File path để ghi outputs
- `GITHUB_REPOSITORY` — `owner/repo` hoặc git URL (nếu được set)
- `GITHUB_SHA` — Commit SHA (nếu được set)
- `GITHUB_REF` — `refs/heads/branch` hoặc `refs/tags/tag` (nếu được set)
- `INPUT_<KEY>` — Inputs từ `with:` (uppercase, kebab-case → SNAKE_CASE)

## Testing

Test một extension:

```bash
# Enqueue demo workflow
./scripts/enqueue-run.sh scripts/builtin-ext-demo.yml

# Watch logs
curl http://localhost:8080/api/runs/<run-id>/logs
```

Hoặc unit test action.yml parsing:

```go
// internal/action/builtin_actions_test.go
func TestParseActionYAML_MyAction(t *testing.T) {
    action, err := action.ParseActionYAML("../../ext/my-action/action.yml")
    assert.NoError(t, err)
    assert.Equal(t, "composite", string(action.Runs.Using))
    assert.Contains(t, action.Inputs, "my-input")
}
```
