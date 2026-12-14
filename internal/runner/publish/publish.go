package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// Env-var contract used by workflows to opt in to the runner publish flow.
// Publish never happens unless BULLER_PUSH_CHANGES is explicitly truthy in the
// job env or the workflow/job env maps.
const (
	EnabledEnv        = "BULLER_PUSH_CHANGES"
	RepoEnv           = "BULLER_PUSH_REPO"    // "owner/repo"; derived from git remote when empty
	BranchEnv         = "BULLER_PUSH_BRANCH"  // default "buller/job-<id>"
	BaseEnv           = "BULLER_PUSH_BASE"    // default branch for the PR base
	TitleEnv          = "BULLER_PR_TITLE"     // default "Buller: automated changes from job <id>"
	CommitMessageEnv  = "BULLER_PUSH_MESSAGE" // default "buller: automated changes from job <id>"
	maxPublishableFileBytes = 1 << 20 // per-file content cap (1 MiB)
)

// PublishOptions carries the resolved publish intent for one job.
type PublishOptions struct {
	Enabled       bool
	Owner         string
	Repo          string
	Branch        string
	BaseBranch    string
	PRTitle       string
	PRBody        string
	CommitMessage string
}

// OptionsFromJob resolves publish intent from job env, workflow env, and the
// selected job's env (job env wins, then job-specific workflow env, then
// workflow-level env). It is pure and unit-testable without a database.
func OptionsFromJob(workflow *models.Workflow, job *models.Job) PublishOptions {
	var opts PublishOptions

	env := map[string]string{}
	if workflow != nil {
		maps.Copy(env, workflow.Env)
	}
	if workflow != nil {
		if selected := selectJob(workflow, job); selected != nil {
			maps.Copy(env, selected.Env)
		}
	}
	if job != nil {
		maps.Copy(env, job.EnvVars)
	}

	if !isTruthy(env[EnabledEnv]) {
		return opts
	}
	opts.Enabled = true

	jobID := ""
	if job != nil {
		jobID = strconv.FormatInt(job.ID, 10)
	}

	if repo := env[RepoEnv]; repo != "" {
		owner, name, ok := ParseRepoRef(repo)
		if ok {
			opts.Owner = owner
			opts.Repo = name
		}
	}
	opts.Branch = env[BranchEnv]
	if opts.Branch == "" {
		opts.Branch = "buller/job-" + jobID
	}
	if opts.Branch == "buller/job-" {
		opts.Branch = "buller/job-unknown"
	}
	opts.BaseBranch = env[BaseEnv]
	opts.PRTitle = env[TitleEnv]
	if opts.PRTitle == "" {
		opts.PRTitle = "Buller: automated changes from job " + jobID
	}
	opts.CommitMessage = env[CommitMessageEnv]
	if opts.CommitMessage == "" {
		opts.CommitMessage = "buller: automated changes from job " + jobID
	}
	opts.PRBody = "Automated changes published by Buller runner for job " + jobID + "."
	return opts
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

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// ParseRepoRef splits "owner/repo" into its parts.
func ParseRepoRef(ref string) (owner, repo string, ok bool) {
	parts := strings.Split(strings.TrimSpace(ref), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// ParseGitRemoteURL extracts owner/repo from common git remote URL forms:
// https://github.com/owner/repo(.git), git@github.com:owner/repo.git,
// ssh://git@github.com/owner/repo.git, and plain owner/repo shorthand.
func ParseGitRemoteURL(remote string) (owner, repo string, ok bool) {
	remote = strings.TrimSpace(remote)
	remote = strings.TrimSuffix(remote, ".git")
	switch {
	case strings.HasPrefix(remote, "https://"), strings.HasPrefix(remote, "http://"):
		rest := remote
		if i := strings.Index(rest, "://"); i >= 0 {
			rest = rest[i+3:]
		}
		// strip credentials and host: host[:port]/owner/repo
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		if slash := strings.Index(rest, "/"); slash >= 0 {
			rest = rest[slash+1:]
			return ParseRepoRef(rest)
		}
	case strings.HasPrefix(remote, "git@"):
		// git@host:owner/repo
		if colon := strings.Index(remote, ":"); colon >= 0 {
			return ParseRepoRef(remote[colon+1:])
		}
	case strings.HasPrefix(remote, "ssh://"):
		rest := strings.TrimPrefix(remote, "ssh://")
		if slash := strings.Index(rest, "/"); slash >= 0 {
			rest = rest[slash+1:]
			if at := strings.LastIndex(rest, "@"); at >= 0 {
				rest = rest[at+1:]
			}
			// Drop leading owner segment for host-form URLs like git@github.com/owner/repo
			parts := strings.Split(rest, "/")
			if len(parts) >= 2 {
				// If the first segment looks like a host (contains a dot), skip it.
				if strings.Contains(parts[0], ".") {
					return ParseRepoRef(strings.Join(parts[1:], "/"))
				}
				return ParseRepoRef(rest)
			}
		}
	default:
		return ParseRepoRef(remote)
	}
	return "", "", false
}

// RepoFromWorkspace reads remote.origin.url from the workspace git repo.
func RepoFromWorkspace(workspaceDir string) (owner, repo string, ok bool) {
	out, err := gitOutput(workspaceDir, "config", "--get", "remote.origin.url")
	if err != nil || out == "" {
		return "", "", false
	}
	return ParseGitRemoteURL(strings.TrimSpace(out))
}

// gitOutput runs a git command inside dir and returns stdout with surrounding
// whitespace removed. Porcelain consumers must re-derive per-line fields rather
// than relying on fixed columns of the first line, because the outer trim can
// strip a porcelain line's leading status column (e.g. " M file").
func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// ChangedFiles returns the workspace-relative paths of files that are new or
// modified relative to HEAD, using git status --porcelain. Deleted files are
// skipped (the MCP push_files tool cannot express deletions) and reported via
// the second return value. When the workspace has no .git directory the
// function reports no files and ok=false — the runner then skips publish.
func ChangedFiles(workspaceDir string) (paths []string, deleted []string, ok bool, err error) {
	if _, statErr := os.Stat(filepath.Join(workspaceDir, ".git")); statErr != nil {
		return nil, nil, false, nil
	}
	out, err := gitOutput(workspaceDir, "status", "--porcelain")
	if err != nil {
		return nil, nil, true, fmt.Errorf("git status failed: %w", err)
	}
	if out == "" {
		return nil, nil, true, nil
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(out, "\n") {
		if len(line) < 4 {
			continue
		}
		status := line[:2]
		pathPart := line[3:]
		// Rename entries: "R  old -> new"; push the new path.
		if arrow := strings.Index(pathPart, " -> "); arrow >= 0 {
			pathPart = pathPart[arrow+4:]
		}
		pathPart = strings.Trim(pathPart, `"`)
		if pathPart == "" || seen[pathPart] {
			continue
		}
		if strings.Contains(status, "D") {
			deleted = append(deleted, pathPart)
			continue
		}
		seen[pathPart] = true
		paths = append(paths, pathPart)
	}
	return paths, deleted, true, nil
}

// PublishFile is one workspace file staged for push.
type PublishFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// PublishResult summarizes one publish run. Failures are non-fatal for the job.
type PublishResult struct {
	PushedFiles int
	PRCreated   bool
	Skipped     []string
	Notes       []string
}

// Publish collects changed files from workspaceDir and performs the MCP call
// sequence github__create_branch → github__push_files → github__create_pull_request
// through the Edge Gateway. opts.Owner/Repo are filled from the workspace git
// remote when unset. Failures are logged and recorded in the result notes —
// they never fail the job.
func Publish(ctx context.Context, workspaceDir string, opts PublishOptions, client *MCPClient, logger zerolog.Logger) PublishResult {
	var res PublishResult

	changed, deleted, gitOK, err := ChangedFiles(workspaceDir)
	if err != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("failed to list changed files: %v", err))
		return res
	}
	if !gitOK {
		res.Notes = append(res.Notes, "workspace has no git checkout; publish skipped")
		return res
	}
	for _, d := range deleted {
		res.Skipped = append(res.Skipped, "deleted file not pushed: "+d)
	}
	if len(changed) == 0 {
		res.Notes = append(res.Notes, "no changed files to publish")
		return res
	}

	if opts.Owner == "" || opts.Repo == "" {
		owner, repo, ok := RepoFromWorkspace(workspaceDir)
		if !ok {
			res.Notes = append(res.Notes, "could not resolve owner/repo from workspace git remote")
			return res
		}
		opts.Owner, opts.Repo = owner, repo
	}

	files := make([]PublishFile, 0, len(changed))
	for _, rel := range changed {
		full := filepath.Join(workspaceDir, filepath.FromSlash(rel))
		info, statErr := os.Stat(full)
		if statErr != nil {
			res.Skipped = append(res.Skipped, "unreadable file skipped: "+rel)
			continue
		}
		if info.Size() > maxPublishableFileBytes {
			res.Skipped = append(res.Skipped, fmt.Sprintf("file exceeds %d bytes and was skipped: %s", maxPublishableFileBytes, rel))
			continue
		}
		data, readErr := os.ReadFile(full)
		if readErr != nil {
			res.Skipped = append(res.Skipped, "unreadable file skipped: "+rel)
			continue
		}
		files = append(files, PublishFile{Path: filepath.ToSlash(rel), Content: string(data)})
	}
	if len(files) == 0 {
		res.Notes = append(res.Notes, "no readable changed files to publish")
		return res
	}

	// 1. Create branch (skip when it already exists).
	branchArgs := map[string]any{
		"owner":  opts.Owner,
		"repo":   opts.Repo,
		"branch": opts.Branch,
	}
	if opts.BaseBranch != "" {
		branchArgs["from_branch"] = opts.BaseBranch
	}
	if _, err := client.CallTool(ctx, "github__create_branch", branchArgs); err != nil {
		if isAlreadyExists(err.Error()) {
			res.Notes = append(res.Notes, "branch already exists: "+opts.Branch)
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("create_branch failed (continuing): %v", err))
		}
	}

	// 2. Push files.
	rawFiles := make([]map[string]any, 0, len(files))
	for _, f := range files {
		rawFiles = append(rawFiles, map[string]any{"path": f.Path, "content": f.Content})
	}
	if _, err := client.CallTool(ctx, "github__push_files", map[string]any{
		"owner":   opts.Owner,
		"repo":    opts.Repo,
		"branch":  opts.Branch,
		"files":   rawFiles,
		"message": opts.CommitMessage,
	}); err != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("push_files failed: %v", err))
		return res
	}
	res.PushedFiles = len(files)

	// 3. Open pull request (skip when one already exists).
	prArgs := map[string]any{
		"owner":  opts.Owner,
		"repo":   opts.Repo,
		"title":  opts.PRTitle,
		"head":   opts.Branch,
		"body":   opts.PRBody,
	}
	if opts.BaseBranch != "" {
		prArgs["base"] = opts.BaseBranch
	}
	if _, err := client.CallTool(ctx, "github__create_pull_request", prArgs); err != nil {
		if isAlreadyExists(err.Error()) {
			res.Notes = append(res.Notes, "pull request already exists for branch: "+opts.Branch)
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("create_pull_request failed: %v", err))
		}
	} else {
		res.PRCreated = true
	}

	logger.Info().
		Str("owner", opts.Owner).
		Str("repo", opts.Repo).
		Str("branch", opts.Branch).
		Int("pushed_files", res.PushedFiles).
		Bool("pr_created", res.PRCreated).
		Msg("publish flow complete")
	return res
}

// isAlreadyExists matches common upstream messages for duplicate branches/PRs
// so the flow can continue instead of failing the job.
func isAlreadyExists(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "already exists") ||
		strings.Contains(m, "already_exist") ||
		strings.Contains(m, "reference already exists") ||
		strings.Contains(m, "duplicate")
}

// Summary renders a publish result for job output records. It never includes
// file contents or credentials.
func (r PublishResult) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "published %d file(s)", r.PushedFiles)
	if r.PRCreated {
		b.WriteString("; pull request opened")
	}
	for _, n := range r.Notes {
		b.WriteString("; ")
		b.WriteString(n)
	}
	for _, s := range r.Skipped {
		b.WriteString("; ")
		b.WriteString(s)
	}
	return b.String()
}

// WorkspaceKept reports whether the execution backend must keep the job
// workspace directory on disk so the runner can publish changes after the job
// finishes. The worker removes the directory itself after publishing.
func WorkspaceKept(workflow *models.Workflow, job *models.Job) bool {
	return OptionsFromJob(workflow, job).Enabled
}

// EncodeFilesJSON is used by tests to round-trip the push_files payload shape.
func EncodeFilesJSON(files []PublishFile) (string, error) {
	b, err := json.Marshal(files)
	return string(b), err
}
