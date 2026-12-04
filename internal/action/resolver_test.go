package action

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rs/zerolog"
)

// testdataDir returns the absolute path to internal/action/testdata.
func testdataDir(t *testing.T) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(filename), "testdata")
}

// ---------------------------------------------------------------------------
// ParseActionRef
// ---------------------------------------------------------------------------

func TestParseActionRef_Docker(t *testing.T) {
	ref, err := ParseActionRef("docker://alpine:3.19")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Type != ActionRefDocker {
		t.Fatalf("expected ActionRefDocker, got %d", ref.Type)
	}
	if ref.DockerImage != "alpine:3.19" {
		t.Fatalf("expected DockerImage=alpine:3.19, got %q", ref.DockerImage)
	}
}

func TestParseActionRef_LocalSimple(t *testing.T) {
	ref, err := ParseActionRef("./my-action")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Type != ActionRefLocal {
		t.Fatalf("expected ActionRefLocal, got %d", ref.Type)
	}
	if ref.LocalPath != "./my-action" {
		t.Fatalf("expected LocalPath=./my-action, got %q", ref.LocalPath)
	}
}

func TestParseActionRef_LocalGitHubActions(t *testing.T) {
	ref, err := ParseActionRef("./.github/actions/setup")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Type != ActionRefLocal {
		t.Fatalf("expected ActionRefLocal, got %d", ref.Type)
	}
	if ref.LocalPath != "./.github/actions/setup" {
		t.Fatalf("expected LocalPath=./.github/actions/setup, got %q", ref.LocalPath)
	}
}

func TestParseActionRef_RemoteSimple(t *testing.T) {
	ref, err := ParseActionRef("actions/checkout@v4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Type != ActionRefRemote {
		t.Fatalf("expected ActionRefRemote, got %d", ref.Type)
	}
	if ref.Owner != "actions" {
		t.Fatalf("expected Owner=actions, got %q", ref.Owner)
	}
	if ref.Repo != "checkout" {
		t.Fatalf("expected Repo=checkout, got %q", ref.Repo)
	}
	if ref.Ref != "v4" {
		t.Fatalf("expected Ref=v4, got %q", ref.Ref)
	}
	if ref.SubPath != "" {
		t.Fatalf("expected empty SubPath, got %q", ref.SubPath)
	}
}

func TestParseActionRef_RemoteWithSubPath(t *testing.T) {
	ref, err := ParseActionRef("org/repo/sub/dir@abc123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ref.Type != ActionRefRemote {
		t.Fatalf("expected ActionRefRemote, got %d", ref.Type)
	}
	if ref.Owner != "org" {
		t.Fatalf("expected Owner=org, got %q", ref.Owner)
	}
	if ref.Repo != "repo" {
		t.Fatalf("expected Repo=repo, got %q", ref.Repo)
	}
	if ref.SubPath != "sub/dir" {
		t.Fatalf("expected SubPath=sub/dir, got %q", ref.SubPath)
	}
	if ref.Ref != "abc123" {
		t.Fatalf("expected Ref=abc123, got %q", ref.Ref)
	}
}

func TestParseActionRef_ErrorMissingAt(t *testing.T) {
	_, err := ParseActionRef("bad-format")
	if err == nil {
		t.Fatal("expected error for missing @ref, got nil")
	}
}

func TestParseActionRef_ErrorRemoteNoAt(t *testing.T) {
	_, err := ParseActionRef("actions/checkout")
	if err == nil {
		t.Fatal("expected error for remote ref without @, got nil")
	}
}

// ---------------------------------------------------------------------------
// ParseActionYAML
// ---------------------------------------------------------------------------

func TestParseActionYAML_Fixture(t *testing.T) {
	dir := filepath.Join(testdataDir(t), "actions", "greet")
	action, err := ParseActionYAML(dir)
	if err != nil {
		t.Fatalf("ParseActionYAML: %v", err)
	}

	if action.Name != "Greet" {
		t.Errorf("Name: want Greet, got %q", action.Name)
	}
	if action.Description != "Says hello" {
		t.Errorf("Description: want 'Says hello', got %q", action.Description)
	}

	inp, ok := action.Inputs["name"]
	if !ok {
		t.Fatal("missing input 'name'")
	}
	if inp.Default != "World" {
		t.Errorf("input name default: want World, got %q", inp.Default)
	}
	if !inp.Required {
		t.Error("input name required: want true, got false")
	}

	out, ok := action.Outputs["greeting"]
	if !ok {
		t.Fatal("missing output 'greeting'")
	}
	if out.Value != "${{ steps.greet.outputs.message }}" {
		t.Errorf("output greeting value: got %q", out.Value)
	}

	if action.Runs.Using != "composite" {
		t.Errorf("runs.using: want composite, got %q", action.Runs.Using)
	}
	if len(action.Runs.Steps) != 1 {
		t.Fatalf("runs.steps: want 1, got %d", len(action.Runs.Steps))
	}
	if action.Runs.Steps[0].ID != "greet" {
		t.Errorf("step id: want greet, got %q", action.Runs.Steps[0].ID)
	}

	// ApplyDefaults must have been called
	if action.Runs.PreIf != "always()" {
		t.Errorf("PreIf: want always(), got %q", action.Runs.PreIf)
	}
	if action.Runs.PostIf != "always()" {
		t.Errorf("PostIf: want always(), got %q", action.Runs.PostIf)
	}
}

func TestParseActionYAML_MissingFile(t *testing.T) {
	_, err := ParseActionYAML("/nonexistent/path")
	if err == nil {
		t.Fatal("expected error for missing action.yml, got nil")
	}
}

// ---------------------------------------------------------------------------
// Resolver.Resolve — local path
// ---------------------------------------------------------------------------

func TestResolver_Resolve_Local(t *testing.T) {
	logger := zerolog.Nop()
	resolver := NewResolver(RegistryConfig{}, t.TempDir(), logger)

	workspacePath := testdataDir(t)
	ref := ActionRef{
		Type:      ActionRefLocal,
		LocalPath: "./actions/greet",
	}

	actionDir, action, err := resolver.Resolve(context.Background(), ref, workspacePath)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	expectedDir := filepath.Clean(filepath.Join(workspacePath, "./actions/greet"))
	if actionDir != expectedDir {
		t.Errorf("actionDir: want %q, got %q", expectedDir, actionDir)
	}
	if action == nil {
		t.Fatal("action is nil")
	}
	if action.Name != "Greet" {
		t.Errorf("action.Name: want Greet, got %q", action.Name)
	}
}

func TestResolver_Resolve_Docker(t *testing.T) {
	logger := zerolog.Nop()
	resolver := NewResolver(RegistryConfig{}, t.TempDir(), logger)

	ref := ActionRef{
		Type:        ActionRefDocker,
		DockerImage: "alpine:3.19",
	}

	actionDir, action, err := resolver.Resolve(context.Background(), ref, "/workspace")
	if err != nil {
		t.Fatalf("Resolve docker: %v", err)
	}
	if actionDir != "" {
		t.Errorf("expected empty actionDir for docker ref, got %q", actionDir)
	}
	if action != nil {
		t.Errorf("expected nil action for docker ref, got %+v", action)
	}
}
