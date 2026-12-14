package publish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func hasGit() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// initRepo creates a temporary git repo with one committed file and returns the
// repo path.
func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("setup %v: %s", args, out)
		}
	}
	run("git", "init", "-b", "main")
	run("git", "config", "user.email", "test@example.com")
	run("git", "config", "user.name", "Test")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "initial.txt"), []byte("initial"), 0o644))
	run("git", "add", ".")
	run("git", "commit", "-m", "initial")
	run("git", "remote", "add", "origin", "https://github.com/owner/repo.git")
	return dir
}

// --- MCPClient tests ---

func TestMCPClient_CallTool_Success(t *testing.T) {
	var capturedAuth, capturedMethod string
	var capturedName string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		capturedMethod = req.Method
		capturedName = req.Params.Name

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result":  json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`),
		})
	}))
	defer srv.Close()

	client := NewMCPClient(srv.URL, "test-jwt")
	result, err := client.CallTool(context.Background(), "github__create_branch", map[string]any{"owner": "o", "repo": "r", "branch": "b"})

	require.NoError(t, err)
	assert.NotEmpty(t, result)
	assert.Equal(t, "Bearer test-jwt", capturedAuth)
	assert.Equal(t, "tools/call", capturedMethod)
	assert.Equal(t, "github__create_branch", capturedName)
}

func TestMCPClient_CallTool_RPCError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"error":   map[string]any{"code": -32602, "message": "insufficient permissions"},
		})
	}))
	defer srv.Close()

	client := NewMCPClient(srv.URL, "jwt")
	_, err := client.CallTool(context.Background(), "github__push_files", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "insufficient permissions")
}

func TestMCPClient_CallTool_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewMCPClient(srv.URL, "jwt")
	_, err := client.CallTool(context.Background(), "github__list_branches", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
}

// --- OptionsFromJob tests ---

func TestOptionsFromJob_DisabledByDefault(t *testing.T) {
	wf := &models.Workflow{Name: "test", Jobs: map[string]models.WorkflowJob{"build": {Steps: []models.Step{{Run: "echo"}}}}}
	job := &models.Job{ID: 1}
	opts := OptionsFromJob(wf, job)
	assert.False(t, opts.Enabled)
}

func TestOptionsFromJob_EnabledViaJobEnv(t *testing.T) {
	wf := &models.Workflow{Name: "test", Jobs: map[string]models.WorkflowJob{"build": {Steps: []models.Step{{Run: "echo"}}}}}
	job := &models.Job{ID: 42, EnvVars: map[string]string{EnabledEnv: "true", RepoEnv: "acme/widget"}}
	opts := OptionsFromJob(wf, job)
	require.True(t, opts.Enabled)
	assert.Equal(t, "acme", opts.Owner)
	assert.Equal(t, "widget", opts.Repo)
	assert.Equal(t, "buller/job-42", opts.Branch)
	assert.Contains(t, opts.PRTitle, "42")
}

func TestOptionsFromJob_WorkflowEnvOverriddenByJobEnv(t *testing.T) {
	wf := &models.Workflow{
		Name: "test",
		Env:  map[string]string{EnabledEnv: "true", BranchEnv: "wf-branch"},
		Jobs: map[string]models.WorkflowJob{"build": {Steps: []models.Step{{Run: "echo"}}}},
	}
	job := &models.Job{ID: 1, EnvVars: map[string]string{BranchEnv: "job-branch"}}
	opts := OptionsFromJob(wf, job)
	require.True(t, opts.Enabled)
	assert.Equal(t, "job-branch", opts.Branch, "job env must win over workflow env")
}

func TestOptionsFromJob_CustomTitle(t *testing.T) {
	wf := &models.Workflow{Name: "t", Jobs: map[string]models.WorkflowJob{"j": {Steps: []models.Step{{Run: "x"}}}}}
	job := &models.Job{ID: 7, EnvVars: map[string]string{EnabledEnv: "1", TitleEnv: "My PR"}}
	opts := OptionsFromJob(wf, job)
	assert.Equal(t, "My PR", opts.PRTitle)
}

// --- ParseRepoRef tests ---

func TestParseRepoRef(t *testing.T) {
	cases := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"owner/repo", "owner", "repo", true},
		{"a/b", "a", "b", true},
		{"bad", "", "", false},
		{"", "", "", false},
		{"a/b/c", "", "", false},
	}
	for _, tc := range cases {
		o, r, ok := ParseRepoRef(tc.in)
		assert.Equal(t, tc.ok, ok, tc.in)
		assert.Equal(t, tc.owner, o, tc.in)
		assert.Equal(t, tc.repo, r, tc.in)
	}
}

// --- ParseGitRemoteURL tests ---

func TestParseGitRemoteURL(t *testing.T) {
	cases := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"https://github.com/owner/repo.git", "owner", "repo", true},
		{"https://github.com/owner/repo", "owner", "repo", true},
		{"git@github.com:owner/repo.git", "owner", "repo", true},
		{"owner/repo", "owner", "repo", true},
		{"notaurl", "", "", false},
	}
	for _, tc := range cases {
		o, r, ok := ParseGitRemoteURL(tc.in)
		assert.Equal(t, tc.ok, ok, tc.in)
		if tc.ok {
			assert.Equal(t, tc.owner, o, tc.in)
			assert.Equal(t, tc.repo, r, tc.in)
		}
	}
}

// --- ChangedFiles tests ---

func TestChangedFiles_NoGit(t *testing.T) {
	dir := t.TempDir()
	_, _, ok, err := ChangedFiles(dir)
	require.NoError(t, err)
	assert.False(t, ok, "no .git dir should return ok=false")
}

func TestChangedFiles_WithModifiedAndUntracked(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	dir := initRepo(t)

	// Modify a tracked file and add an untracked one.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "initial.txt"), []byte("modified"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o644))

	paths, deleted, ok, err := ChangedFiles(dir)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Empty(t, deleted)
	assert.Contains(t, paths, "initial.txt")
	assert.Contains(t, paths, "new.txt")
}

func TestChangedFiles_DeletedExcluded(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	dir := initRepo(t)
	require.NoError(t, os.Remove(filepath.Join(dir, "initial.txt")))

	run := func(args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Run()
	}
	run("git", "rm", "initial.txt")

	paths, deleted, ok, err := ChangedFiles(dir)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Empty(t, paths)
	assert.Contains(t, deleted, "initial.txt")
}

// --- Full publish flow stub test ---

func TestPublish_FullFlowStub(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	dir := initRepo(t)
	// Add a changed file so there is something to push.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "output.md"), []byte("# Hello"), 0o644))

	var calls []string
	var pushedFiles []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		calls = append(calls, req.Params.Name)

		if req.Params.Name == "github__push_files" {
			if args := req.Params.Arguments; args != nil {
				if files, ok := args["files"].([]any); ok {
					for _, f := range files {
						if m, ok := f.(map[string]any); ok {
							pushedFiles = append(pushedFiles, m)
						}
					}
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result":  json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`),
		})
	}))
	defer srv.Close()

	client := NewMCPClient(srv.URL, "test-jwt")
	opts := PublishOptions{
		Enabled:       true,
		Owner:         "owner",
		Repo:          "repo",
		Branch:        "buller/test",
		BaseBranch:    "main",
		PRTitle:       "Test PR",
		CommitMessage: "test: publish",
	}

	res := Publish(context.Background(), dir, opts, client, noopLogger())
	assert.Equal(t, 1, res.PushedFiles, "output.md should be pushed")
	assert.True(t, res.PRCreated)
	assert.Empty(t, res.Notes, strings.Join(res.Notes, "; "))

	require.Equal(t, 3, len(calls), "expected create_branch, push_files, create_pull_request")
	assert.Equal(t, "github__create_branch", calls[0])
	assert.Equal(t, "github__push_files", calls[1])
	assert.Equal(t, "github__create_pull_request", calls[2])

	require.Len(t, pushedFiles, 1)
	assert.Equal(t, "output.md", pushedFiles[0]["path"])
	assert.Equal(t, "# Hello", pushedFiles[0]["content"])
}

func TestPublish_BranchAlreadyExists_ContinuesToPush(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	dir := initRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0o644))

	call := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call++
		w.Header().Set("Content-Type", "application/json")
		if call == 1 {
			// create_branch: return "already exists" error.
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"error":   map[string]any{"code": -32602, "message": "reference already exists"},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result":  json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`),
		})
	}))
	defer srv.Close()

	client := NewMCPClient(srv.URL, "jwt")
	res := Publish(context.Background(), dir, PublishOptions{
		Enabled: true, Owner: "o", Repo: "r", Branch: "b", CommitMessage: "c", PRTitle: "t",
	}, client, noopLogger())

	assert.Equal(t, 1, res.PushedFiles)
	assert.True(t, res.PRCreated)
	// branch-exists note added but publish continues.
	assert.Contains(t, res.Notes, "branch already exists: b")
}

func TestPublish_NoChangedFiles(t *testing.T) {
	if !hasGit() {
		t.Skip("git not in PATH")
	}
	dir := initRepo(t)
	// No changes — git status returns nothing.
	res := Publish(context.Background(), dir, PublishOptions{Enabled: true, Owner: "o", Repo: "r"}, NewMCPClient("http://unused", ""), noopLogger())
	assert.Equal(t, 0, res.PushedFiles)
	assert.Contains(t, res.Notes[0], "no changed files")
}

func TestIsAlreadyExists(t *testing.T) {
	assert.True(t, isAlreadyExists("reference already exists"))
	assert.True(t, isAlreadyExists("already_exist"))
	assert.True(t, isAlreadyExists("duplicate"))
	assert.False(t, isAlreadyExists("some other error"))
}

func noopLogger() zerolog.Logger {
	return zerolog.Nop()
}
