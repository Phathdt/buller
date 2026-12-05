package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

func newTestExecutor(t *testing.T) (*Executor, string, *bytes.Buffer) {
	t.Helper()

	var out bytes.Buffer
	dir := t.TempDir()
	return NewExecutor(dir, &out), dir, &out
}

func toolsByName(t *testing.T, e *Executor) map[string]anthropic.BetaTool {
	t.Helper()

	list, err := e.Tools()
	if err != nil {
		t.Fatalf("Tools() error: %v", err)
	}

	byName := make(map[string]anthropic.BetaTool, len(list))
	for _, tool := range list {
		byName[tool.Name()] = tool
	}

	for _, name := range []string{"read_file", "write_file", "list_files"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("missing tool %q", name)
		}
	}
	if len(byName) != 3 {
		t.Fatalf("want 3 tools, got %d", len(byName))
	}

	return byName
}

func runTool(t *testing.T, tool anthropic.BetaTool, input any) (string, error) {
	t.Helper()

	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}

	blocks, err := tool.Execute(context.Background(), raw)
	if err != nil {
		return "", err
	}
	if len(blocks) != 1 || blocks[0].OfText == nil {
		t.Fatalf("unexpected tool result blocks: %+v", blocks)
	}

	return blocks[0].OfText.Text, nil
}

func TestWriteFileEmitsFileCreatedEvent(t *testing.T) {
	e, workspace, out := newTestExecutor(t)
	tools := toolsByName(t, e)

	result, err := runTool(t, tools["write_file"], map[string]string{
		"path":    "plans/PRD.md",
		"content": "# PRD\n",
	})
	if err != nil {
		t.Fatalf("write_file error: %v", err)
	}
	if !strings.Contains(result, "plans/PRD.md") {
		t.Errorf("write_file result %q does not mention path", result)
	}

	written, err := os.ReadFile(filepath.Join(workspace, "plans", "PRD.md"))
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(written) != "# PRD\n" {
		t.Errorf("written content = %q", written)
	}

	want := `EVENT: {"type":"file_created","path":"plans/PRD.md"}`
	if !strings.Contains(out.String(), want) {
		t.Errorf("missing event line %q in output %q", want, out.String())
	}
}

func TestReadAndListRoundTrip(t *testing.T) {
	e, _, _ := newTestExecutor(t)
	tools := toolsByName(t, e)

	if _, err := runTool(t, tools["write_file"], map[string]string{
		"path":    "docs/architecture.md",
		"content": "architecture",
	}); err != nil {
		t.Fatalf("write_file error: %v", err)
	}

	content, err := runTool(t, tools["read_file"], map[string]string{"path": "docs/architecture.md"})
	if err != nil {
		t.Fatalf("read_file error: %v", err)
	}
	if content != "architecture" {
		t.Errorf("read_file content = %q", content)
	}

	listing, err := runTool(t, tools["list_files"], map[string]string{"path": "docs"})
	if err != nil {
		t.Fatalf("list_files error: %v", err)
	}
	if !strings.Contains(listing, "architecture.md") {
		t.Errorf("list_files output %q missing file", listing)
	}
}

func TestRejectsPathsOutsideWorkspace(t *testing.T) {
	e, workspace, out := newTestExecutor(t)
	tools := toolsByName(t, e)

	for _, path := range []string{"../escape.txt", "/etc/passwd", "docs/../../escape.txt"} {
		if _, err := runTool(t, tools["write_file"], map[string]string{
			"path":    path,
			"content": "nope",
		}); err == nil {
			t.Errorf("write_file(%q) succeeded, want error", path)
		}
	}

	if _, err := os.Stat(filepath.Join(workspace, "..", "escape.txt")); err == nil {
		t.Error("file escaped workspace")
	}
	if strings.Contains(out.String(), "EVENT:") {
		t.Errorf("path rejection must not emit events, got %q", out.String())
	}
}

func TestWriteFileCreatesNestedDirectories(t *testing.T) {
	e, workspace, _ := newTestExecutor(t)
	tools := toolsByName(t, e)

	if _, err := runTool(t, tools["write_file"], map[string]string{
		"path":    "a/b/c/file.txt",
		"content": "ok",
	}); err != nil {
		t.Fatalf("write_file error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(workspace, "a", "b", "c", "file.txt")); err != nil {
		t.Fatalf("nested file not created: %v", err)
	}
}
