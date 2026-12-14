// Package checkout performs runner-side git clones into the job workspace
// before the job container starts. The clone runs on the runner host with the
// checkout PAT supplied through a GIT_ASKPASS helper, so GitHub credentials
// never appear in process argv, logs, or the job container environment.
package checkout

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// gitTokenEnvVar carries the checkout PAT to the GIT_ASKPASS helper process.
// It is set only in the environment of the git child process and is never
// logged.
const gitTokenEnvVar = "BULLER_GIT_TOKEN"

// StepInputs captures the repository/ref/path a checkout step asks for.
type StepInputs struct {
	Repository string
	Ref        string
	Path       string
}

// StepFromWorkflow scans the job's workflow for a checkout action step and
// resolves its inputs. Step `with:` entries win, then job env vars, then
// workflow-level env (GITHUB_REPOSITORY / GITHUB_REF). The second return is
// false when the selected job has no checkout step.
func StepFromWorkflow(workflow *models.Workflow, job *models.Job) (StepInputs, bool) {
	selected := selectJob(workflow, job)
	if selected == nil {
		return StepInputs{}, false
	}

	// env is used for future resolution of GITHUB_REPOSITORY / GITHUB_REF
	// fall-through; unused at present but retained for the merge path.
	_ = workflowEnv(workflow, job)
	inputs := StepInputs{Path: "."}

	for _, step := range selected.Steps {
		if !isCheckoutUses(step.Uses) {
			continue
		}
		if v := step.With["repository"]; v != "" {
			inputs.Repository = v
		}
		if v := step.With["ref"]; v != "" {
			inputs.Ref = v
		}
		if v := step.With["path"]; v != "" {
			inputs.Path = v
		}
		return inputs, true
	}
	return StepInputs{}, false
}

// selectJob picks the workflow job matching job.JobName, falling back to the
// first job for single-job workflows.
func selectJob(workflow *models.Workflow, job *models.Job) *models.WorkflowJob {
	if job != nil && job.JobName != nil && *job.JobName != "" {
		if wfJob, ok := workflow.Jobs[*job.JobName]; ok {
			return &wfJob
		}
	}
	for _, wfJob := range workflow.Jobs {
		wfJobCopy := wfJob
		return &wfJobCopy
	}
	return nil
}

// workflowEnv merges publish/checkout-relevant env lookup sources: job env vars
// win over workflow-level env.
func workflowEnv(workflow *models.Workflow, job *models.Job) map[string]string {
	env := map[string]string{}
	if workflow != nil {
		maps.Copy(env, workflow.Env)
	}
	if job != nil {
		maps.Copy(env, job.EnvVars)
	}
	return env
}

// isCheckoutUses reports whether a `uses:` reference targets a checkout action,
// matching both local (`./ext/checkout`) and remote (`actions/checkout@v4`)
// forms.
func isCheckoutUses(uses string) bool {
	return uses != "" && strings.Contains(strings.ToLower(uses), "checkout")
}

// CloneOptions describes one runner-side clone.
type CloneOptions struct {
	// Repository is the repo URL or owner/repo shorthand. It must not embed
	// credentials; authentication is supplied via GIT_ASKPASS when Token is set.
	Repository string
	// Ref is a branch, tag, or 40-hex commit SHA. Empty means default branch.
	Ref string
	// DestPath is the absolute destination directory on the runner host.
	DestPath string
	// Token is the checkout PAT. Optional; public repos clone without it.
	Token string
}

// Clone clones Repository into opts.DestPath on the runner host. It is a
// no-op when the destination already contains a .git directory (the runner
// cloned it on a previous attempt), which the in-container checkout action
// also treats as its fast path. Failures are returned as errors; callers log
// them and fall back to the in-container checkout action.
func Clone(ctx context.Context, opts CloneOptions, logger zerolog.Logger) error {
	repoURL, err := ExpandRepository(opts.Repository)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(opts.DestPath) {
		return fmt.Errorf("checkout: destination path must be absolute: %s", opts.DestPath)
	}

	if err := os.MkdirAll(opts.DestPath, 0o755); err != nil {
		return fmt.Errorf("checkout: create destination: %w", err)
	}

	if _, err := os.Stat(filepath.Join(opts.DestPath, ".git")); err == nil {
		logger.Info().Str("dest", opts.DestPath).Msg("checkout: workspace already populated, skipping clone")
		return nil
	}

	ref := NormalizeRef(opts.Ref)

	askpass, cleanup, err := newAskpass(opts.Token)
	if err != nil {
		return fmt.Errorf("checkout: prepare credentials: %w", err)
	}
	defer cleanup()

	runGit := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if askpass != "" {
			cmd.Env = append(cmd.Env, "GIT_ASKPASS="+askpass, gitTokenEnvVar+"="+opts.Token)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s failed: %s", args[0], redact(string(out), opts.Token))
		}
		return string(out), nil
	}

	logger.Info().Str("dest", opts.DestPath).Str("ref", ref).Msg("checkout: cloning repository into workspace")

	var cloneErr error
	switch {
	case isCommitSHA(ref):
		// Full clone so the SHA object is present locally, then detach to it.
		_, cloneErr = runGit("clone", "--", repoURL, opts.DestPath)
		if cloneErr == nil {
			_, cloneErr = runGit("-C", opts.DestPath, "checkout", "--quiet", "--detach", ref)
		}
	case ref != "":
		_, cloneErr = runGit("clone", "--depth", "1", "--branch", ref, "--", repoURL, opts.DestPath)
	default:
		_, cloneErr = runGit("clone", "--depth", "1", "--", repoURL, opts.DestPath)
	}
	if cloneErr != nil {
		return fmt.Errorf("checkout: %w", cloneErr)
	}

	return nil
}

// ExpandRepository turns an owner/repo shorthand into an HTTPS clone URL and
// rejects URLs that already embed credentials — credentials must flow through
// the askpass helper, never through the remote URL or argv.
func ExpandRepository(repository string) (string, error) {
	repo := strings.TrimSpace(repository)
	if repo == "" {
		return "", fmt.Errorf("checkout: repository is required")
	}
	switch {
	case strings.HasPrefix(repo, "https://"), strings.HasPrefix(repo, "http://"),
		strings.HasPrefix(repo, "git@"), strings.HasPrefix(repo, "ssh://"),
		strings.HasPrefix(repo, "file://"), strings.HasPrefix(repo, "/"), strings.HasPrefix(repo, "./"):
		if strings.Contains(repo, "@") && !strings.HasPrefix(repo, "git@") && !strings.HasPrefix(repo, "ssh://") {
			return "", fmt.Errorf("checkout: repository URL must not embed credentials")
		}
		return repo, nil
	default:
		// owner/repo shorthand.
		return "https://github.com/" + repo + ".git", nil
	}
}

// NormalizeRef strips refs/heads/ and refs/tags/ prefixes.
func NormalizeRef(ref string) string {
	ref = strings.TrimSpace(ref)
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return strings.TrimPrefix(ref, "refs/heads/")
	case strings.HasPrefix(ref, "refs/tags/"):
		return strings.TrimPrefix(ref, "refs/tags/")
	}
	return ref
}

// isCommitSHA reports whether ref is a 40-hex-character commit SHA.
func isCommitSHA(ref string) bool {
	if len(ref) != 40 {
		return false
	}
	for _, c := range ref {
		if !isHex(c) {
			return false
		}
	}
	return true
}

func isHex(c rune) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		return true
	}
	return false
}

// newAskpass writes a GIT_ASKPASS helper that echoes the token from its
// environment. The token value is never written into the script, argv, or
// logs. It returns ("", noop, nil) when no token is configured. The returned
// cleanup removes the helper directory.
func newAskpass(token string) (string, func(), error) {
	if token == "" {
		return "", func() {}, nil
	}
	dir, err := os.MkdirTemp("", "buller-checkout-")
	if err != nil {
		return "", func() {}, fmt.Errorf("create temp dir: %w", err)
	}
	script := filepath.Join(dir, "askpass.sh")
	content := "#!/bin/sh\necho \"$" + gitTokenEnvVar + "\"\n"
	if err := os.WriteFile(script, []byte(content), 0o700); err != nil {
		os.RemoveAll(dir)
		return "", func() {}, fmt.Errorf("write askpass script: %w", err)
	}
	return script, func() { os.RemoveAll(dir) }, nil
}

// redact replaces any accidental occurrence of the token in git output with a
// placeholder before the output is used in an error message.
func redact(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "[redacted]")
}

// SafeJoin joins workspace and rel, rejecting absolute paths and traversal.
func SafeJoin(workspace, rel string) (string, error) {
	if rel == "" {
		return workspace, nil
	}
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return "", fmt.Errorf("checkout: path must be relative and must not contain '..'")
	}
	return filepath.Join(workspace, filepath.FromSlash(rel)), nil
}
