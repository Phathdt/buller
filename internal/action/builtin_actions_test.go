package action

import (
	"path/filepath"
	"runtime"
	"testing"
)

// repoRoot returns the absolute path to the repository root by walking up
// from the test file's location (internal/action/ -> internal/ -> repo root).
func repoRoot(t *testing.T) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// internal/action/builtin_actions_test.go -> up two levels
	return filepath.Join(filepath.Dir(filename), "..", "..")
}

// ---------------------------------------------------------------------------
// ext/checkout
// ---------------------------------------------------------------------------

func TestParseActionYAML_Checkout(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "checkout")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(checkout): %v", err)
	}

	if action.Runs.Using != "composite" {
		t.Errorf("runs.using: want composite, got %q", action.Runs.Using)
	}
	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}

	for _, key := range []string{"repository", "ref", "path"} {
		if _, ok := action.Inputs[key]; !ok {
			t.Errorf("missing input %q", key)
		}
	}
}

// ---------------------------------------------------------------------------
// ext/setup-go
// ---------------------------------------------------------------------------

func TestParseActionYAML_SetupGo(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "setup-go")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(setup-go): %v", err)
	}

	if action.Runs.Using != "composite" {
		t.Errorf("runs.using: want composite, got %q", action.Runs.Using)
	}
	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}

	if _, ok := action.Inputs["go-version"]; !ok {
		t.Error("missing input 'go-version'")
	}
	if _, ok := action.Outputs["go-version"]; !ok {
		t.Error("missing output 'go-version'")
	}
}

// ---------------------------------------------------------------------------
// ext/setup-node
// ---------------------------------------------------------------------------

func TestParseActionYAML_SetupNode(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "setup-node")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(setup-node): %v", err)
	}

	if action.Runs.Using != "composite" {
		t.Errorf("runs.using: want composite, got %q", action.Runs.Using)
	}
	if len(action.Runs.Steps) != 2 {
		t.Fatalf("runs.steps: want 2, got %d", len(action.Runs.Steps))
	}

	if _, ok := action.Inputs["node-version"]; !ok {
		t.Error("missing input 'node-version'")
	}
	if _, ok := action.Outputs["node-version"]; !ok {
		t.Error("missing output 'node-version'")
	}
}

// ---------------------------------------------------------------------------
// ext/setup-claude
// ---------------------------------------------------------------------------

func TestParseActionYAML_SetupClaude(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "setup-claude")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(setup-claude): %v", err)
	}

	if action.Runs.Using != "composite" {
		t.Errorf("runs.using: want composite, got %q", action.Runs.Using)
	}
	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}

	for _, key := range []string{"api-key", "base-url", "auth-scheme", "version"} {
		if _, ok := action.Inputs[key]; !ok {
			t.Errorf("missing input %q", key)
		}
	}
	if _, ok := action.Outputs["claude-version"]; !ok {
		t.Error("missing output 'claude-version'")
	}
}

// ---------------------------------------------------------------------------
// ext/upload-artifact
// ---------------------------------------------------------------------------

func TestParseActionYAML_UploadArtifact(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "upload-artifact")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(upload-artifact): %v", err)
	}

	if action.Name != "Upload Artifact" {
		t.Errorf("Name = %q, want %q", action.Name, "Upload Artifact")
	}

	if len(action.Inputs) != 3 {
		t.Errorf("len(Inputs) = %d, want 3", len(action.Inputs))
	}

	nameInput, ok := action.Inputs["name"]
	if !ok || !nameInput.Required {
		t.Error("'name' input should be required")
	}

	pathInput, ok := action.Inputs["path"]
	if !ok || !pathInput.Required {
		t.Error("'path' input should be required")
	}

	retentionInput, ok := action.Inputs["retention-days"]
	if !ok || retentionInput.Default != "90" {
		t.Error("'retention-days' should have default '90'")
	}

	if action.Runs.Using != "composite" {
		t.Errorf("Runs.Using = %q, want 'composite'", action.Runs.Using)
	}

	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}
}

// ---------------------------------------------------------------------------
// ext/download-artifact
// ---------------------------------------------------------------------------

func TestParseActionYAML_DownloadArtifact(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "download-artifact")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(download-artifact): %v", err)
	}

	if action.Name != "Download Artifact" {
		t.Errorf("Name = %q, want %q", action.Name, "Download Artifact")
	}

	if len(action.Inputs) != 2 {
		t.Errorf("len(Inputs) = %d, want 2", len(action.Inputs))
	}

	nameInput, ok := action.Inputs["name"]
	if !ok || !nameInput.Required {
		t.Error("'name' input should be required")
	}

	pathInput, ok := action.Inputs["path"]
	if !ok || pathInput.Default != "." {
		t.Error("'path' input should have default '.'")
	}

	if action.Runs.Using != "composite" {
		t.Errorf("Runs.Using = %q, want 'composite'", action.Runs.Using)
	}

	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}
}


// ---------------------------------------------------------------------------
// ext/claude-interact
// ---------------------------------------------------------------------------

func TestParseActionYAML_ClaudeInteract(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "ext", "claude-interact")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML(claude-interact): %v", err)
	}

	if action.Runs.Using != "composite" {
		t.Errorf("Runs.Using = %q, want 'composite'", action.Runs.Using)
	}
	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}

	for _, key := range []string{"mode", "language", "api-key", "base-url", "auth-scheme", "model", "port"} {
		if _, ok := action.Inputs[key]; !ok {
			t.Errorf("missing input %q", key)
		}
	}
	mode, ok := action.Inputs["mode"]
	if !ok || !mode.Required {
		t.Error("'mode' input should be required")
	}
}
