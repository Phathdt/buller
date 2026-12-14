package checkout

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// hasGit reports whether git is available; tests that shell out are skipped
// when it is not.
func hasGit() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// initBareRepo creates a minimal local git repo (not bare) with one commit and
// returns its path. Used as a file:// origin.
func initBareRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("setup git command %v failed: %s", args, out)
		}
	}
	run("git", "init", "-b", "main")
	run("git", "config", "user.email", "test@example.com")
	run("git", "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("git", "add", ".")
	run("git", "commit", "-m", "initial")
	return dir
}

func TestClone_HappyPath(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	origin := initBareRepo(t)
	dest := t.TempDir()

	logger := zerolog.Nop()
	err := Clone(context.Background(), CloneOptions{
		Repository: "file://" + origin,
		DestPath:   dest,
	}, logger)
	if err != nil {
		t.Fatalf("Clone failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
		t.Fatalf(".git dir not found after clone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "hello.txt")); err != nil {
		t.Fatalf("expected hello.txt in clone: %v", err)
	}
}

func TestClone_Idempotent(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	origin := initBareRepo(t)
	dest := t.TempDir()
	logger := zerolog.Nop()

	opts := CloneOptions{Repository: "file://" + origin, DestPath: dest}
	if err := Clone(context.Background(), opts, logger); err != nil {
		t.Fatalf("first clone: %v", err)
	}
	// Second call must be a no-op (workspace already has .git).
	if err := Clone(context.Background(), opts, logger); err != nil {
		t.Fatalf("second clone (no-op) failed: %v", err)
	}
}

func TestClone_WithRef(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	origin := initBareRepo(t)
	dest := t.TempDir()
	logger := zerolog.Nop()

	err := Clone(context.Background(), CloneOptions{
		Repository: "file://" + origin,
		Ref:        "main",
		DestPath:   dest,
	}, logger)
	if err != nil {
		t.Fatalf("Clone with ref: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "hello.txt")); err != nil {
		t.Fatal("expected hello.txt")
	}
}

func TestClone_WithSHARef(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	origin := initBareRepo(t)

	// Get HEAD commit SHA from origin.
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = origin
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	sha := string(out[:40])

	dest := t.TempDir()
	logger := zerolog.Nop()

	err = Clone(context.Background(), CloneOptions{
		Repository: "file://" + origin,
		Ref:        sha,
		DestPath:   dest,
	}, logger)
	if err != nil {
		t.Fatalf("Clone with SHA: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "hello.txt")); err != nil {
		t.Fatal("expected hello.txt after SHA checkout")
	}
}

func TestAskpass_ContentDoesNotContainToken(t *testing.T) {
	token := "supersecrettoken"
	script, cleanup, err := newAskpass(token)
	if err != nil {
		t.Fatalf("newAskpass: %v", err)
	}
	defer cleanup()
	if script == "" {
		t.Fatal("expected askpass script path")
	}
	content, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("read askpass script: %v", err)
	}
	body := string(content)
	if containsLiteral(body, token) {
		t.Fatalf("askpass script must not contain literal token; got:\n%s", body)
	}
	// Script must reference the env var that carries the token.
	if !containsLiteral(body, gitTokenEnvVar) {
		t.Fatalf("askpass script must reference %s; got:\n%s", gitTokenEnvVar, body)
	}
}

func TestExpandRepository(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"owner/repo", "https://github.com/owner/repo.git", false},
		{"https://github.com/a/b.git", "https://github.com/a/b.git", false},
		{"https://github.com/a/b", "https://github.com/a/b", false},
		{"git@github.com:a/b.git", "git@github.com:a/b.git", false},
		{"https://token@github.com/a/b.git", "", true},  // embedded cred rejected
		{"", "", true},
	}
	for _, tc := range cases {
		got, err := ExpandRepository(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ExpandRepository(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ExpandRepository(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ExpandRepository(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeRef(t *testing.T) {
	cases := []struct{ in, want string }{
		{"refs/heads/main", "main"},
		{"refs/tags/v1.0.0", "v1.0.0"},
		{"main", "main"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeRef(tc.in); got != tc.want {
			t.Errorf("NormalizeRef(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStepFromWorkflow_DetectsCheckout(t *testing.T) {
	wf := &models.Workflow{
		Name: "test",
		Jobs: map[string]models.WorkflowJob{
			"build": {
				Steps: []models.Step{
					{
						Uses: "./ext/checkout",
						With: map[string]string{
							"repository": "owner/repo",
							"ref":        "main",
						},
					},
					{Uses: "./ext/claude-interact"},
				},
			},
		},
	}
	job := &models.Job{JobName: strPtr("build")}

	inputs, found := StepFromWorkflow(wf, job)
	if !found {
		t.Fatal("expected checkout step to be found")
	}
	if inputs.Repository != "owner/repo" {
		t.Errorf("Repository = %q", inputs.Repository)
	}
	if inputs.Ref != "main" {
		t.Errorf("Ref = %q", inputs.Ref)
	}
	if inputs.Path != "." {
		t.Errorf("Path = %q (default should be '.')", inputs.Path)
	}
}

func TestStepFromWorkflow_NoCheckoutStep(t *testing.T) {
	wf := &models.Workflow{
		Name: "test",
		Jobs: map[string]models.WorkflowJob{
			"build": {
				Steps: []models.Step{
					{Uses: "./ext/claude-interact"},
				},
			},
		},
	}
	_, found := StepFromWorkflow(wf, nil)
	if found {
		t.Fatal("expected no checkout step")
	}
}

func TestSafeJoin(t *testing.T) {
	cases := []struct {
		ws, rel string
		wantErr bool
	}{
		{"/ws", "sub/dir", false},
		{"/ws", ".", false},
		{"/ws", "", false},
		{"/ws", "/abs", true},
		{"/ws", "../escape", true},
	}
	for _, tc := range cases {
		_, err := SafeJoin(tc.ws, tc.rel)
		if tc.wantErr && err == nil {
			t.Errorf("SafeJoin(%q,%q) expected error", tc.ws, tc.rel)
		} else if !tc.wantErr && err != nil {
			t.Errorf("SafeJoin(%q,%q) unexpected error: %v", tc.ws, tc.rel, err)
		}
	}
}

func strPtr(s string) *string { return &s }

func containsLiteral(s, sub string) bool {
	return sub != "" && len(s) > 0 && contains(s, sub)
}

func contains(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && (s == sub || len(s) > 0 && findStr(s, sub))
}

func findStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
