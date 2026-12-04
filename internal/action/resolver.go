package action

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	gogithttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// ActionRefType classifies the kind of action reference.
type ActionRefType int

const (
	ActionRefRemote ActionRefType = iota
	ActionRefLocal
	ActionRefDocker
)

// ActionRef is the parsed result of a step's uses: string.
type ActionRef struct {
	Type ActionRefType

	// Remote fields
	Owner   string
	Repo    string
	Ref     string  // tag, branch, or SHA
	SubPath string  // non-empty when uses: owner/repo/subdir@ref

	// Local field
	LocalPath string

	// Docker field
	DockerImage string
}

// ParseActionRef parses a uses: string into an ActionRef.
//
// Supported forms:
//
//	docker://alpine:3.19          → ActionRefDocker
//	./local-action                → ActionRefLocal
//	actions/checkout@v4           → ActionRefRemote (no subpath)
//	org/repo/subdir@abc123        → ActionRefRemote (SubPath="subdir")
//	org/repo/sub/dir@abc123       → ActionRefRemote (SubPath="sub/dir")
func ParseActionRef(uses string) (ActionRef, error) {
	// Docker reference
	if strings.HasPrefix(uses, "docker://") {
		return ActionRef{
			Type:        ActionRefDocker,
			DockerImage: strings.TrimPrefix(uses, "docker://"),
		}, nil
	}

	// Local reference
	if strings.HasPrefix(uses, "./") {
		return ActionRef{
			Type:      ActionRefLocal,
			LocalPath: uses,
		}, nil
	}

	// Remote reference — must contain @
	atIdx := strings.LastIndex(uses, "@")
	if atIdx == -1 {
		return ActionRef{}, fmt.Errorf("invalid action ref %q: remote refs must contain '@ref'", uses)
	}

	ref := uses[atIdx+1:]
	path := uses[:atIdx] // e.g. "actions/checkout" or "org/repo/subdir"

	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 2 {
		return ActionRef{}, fmt.Errorf("invalid action ref %q: expected 'owner/repo[@ref]'", uses)
	}

	ar := ActionRef{
		Type:  ActionRefRemote,
		Owner: parts[0],
		Repo:  parts[1],
		Ref:   ref,
	}
	if len(parts) == 3 {
		ar.SubPath = parts[2]
	}
	return ar, nil
}

// RegistryConfig controls where remote actions are fetched from.
type RegistryConfig struct {
	BaseURL string // default: "https://github.com"
	Token   string // optional bearer token for private registries — never logged
}

// Resolver fetches and parses actions referenced in workflow steps.
type Resolver struct {
	registry RegistryConfig
	cache    *ActionCache
	logger   zerolog.Logger
}

// NewResolver creates a Resolver with the given registry config and cache base dir.
func NewResolver(registry RegistryConfig, cacheBaseDir string, logger zerolog.Logger) *Resolver {
	if registry.BaseURL == "" {
		registry.BaseURL = "https://github.com"
	}
	return &Resolver{
		registry: registry,
		cache:    NewActionCache(cacheBaseDir),
		logger:   logger,
	}
}

// Resolve fetches the action identified by ref and returns the on-disk directory
// containing the action and the parsed Action struct.
//
// For docker refs, it returns ("", nil, nil) — the caller reads DockerImage from ref.
// For local refs, it returns the absolute path under workspacePath.
// For remote refs, it clones (shallow, depth 1) from the registry.
func (r *Resolver) Resolve(ctx context.Context, ref ActionRef, workspacePath string) (string, *models.Action, error) {
	switch ref.Type {
	case ActionRefDocker:
		return "", nil, nil

	case ActionRefLocal:
		actionDir := filepath.Clean(filepath.Join(workspacePath, ref.LocalPath))
		action, err := ParseActionYAML(actionDir)
		if err != nil {
			return "", nil, fmt.Errorf("parse local action at %s: %w", actionDir, err)
		}
		return actionDir, action, nil

	case ActionRefRemote:
		return r.resolveRemote(ctx, ref)

	default:
		return "", nil, fmt.Errorf("unknown action ref type %d", ref.Type)
	}
}

func (r *Resolver) resolveRemote(ctx context.Context, ref ActionRef) (string, *models.Action, error) {
	// Check cache first.
	if cloneDir, hit := r.cache.Get(ref.Owner, ref.Repo, ref.Ref); hit {
		actionDir := cloneDir
		if ref.SubPath != "" {
			actionDir = filepath.Join(cloneDir, ref.SubPath)
		}
		action, err := ParseActionYAML(actionDir)
		if err != nil {
			return "", nil, fmt.Errorf("parse cached action %s/%s@%s: %w", ref.Owner, ref.Repo, ref.Ref, err)
		}
		r.logger.Debug().
			Str("owner", ref.Owner).Str("repo", ref.Repo).Str("ref", ref.Ref).
			Msg("action cache hit")
		return actionDir, action, nil
	}

	cloneURL := fmt.Sprintf("%s/%s/%s", strings.TrimRight(r.registry.BaseURL, "/"), ref.Owner, ref.Repo)
	cloneDir := filepath.Join(r.cache.baseDir, fmt.Sprintf("%s-%s-%s", ref.Owner, ref.Repo, sanitizeRef(ref.Ref)))

	r.logger.Info().
		Str("url", cloneURL).Str("ref", ref.Ref).Str("dest", cloneDir).
		Msg("cloning action")

	// Remove stale directory if present.
	if err := os.RemoveAll(cloneDir); err != nil {
		return "", nil, fmt.Errorf("clean clone dir %s: %w", cloneDir, err)
	}

	sha, err := r.cloneAtRef(ctx, cloneURL, cloneDir, ref.Ref)
	if err != nil {
		return "", nil, fmt.Errorf("clone %s/%s@%s: %w", ref.Owner, ref.Repo, ref.Ref, err)
	}

	actionDir := cloneDir
	if ref.SubPath != "" {
		actionDir = filepath.Join(cloneDir, ref.SubPath)
	}

	action, err := ParseActionYAML(actionDir)
	if err != nil {
		return "", nil, fmt.Errorf("parse action %s/%s@%s: %w", ref.Owner, ref.Repo, ref.Ref, err)
	}

	r.cache.Put(ref.Owner, ref.Repo, ref.Ref, sha, cloneDir)
	return actionDir, action, nil
}

// cloneAtRef performs a shallow clone of cloneURL into destDir, checking out
// the given ref (tag, branch, or SHA). It returns the resolved commit SHA.
//
// Strategy: try as a tag ref first, then as a branch ref. go-git requires a
// full plumbing.ReferenceName for SingleBranch clones.
func (r *Resolver) cloneAtRef(ctx context.Context, cloneURL, destDir, ref string) (string, error) {
	var auth *gogithttp.BasicAuth
	if r.registry.Token != "" {
		auth = &gogithttp.BasicAuth{Username: "x-token", Password: r.registry.Token}
	}

	// Candidates: tag first, then branch. If neither works we fall back to
	// cloning without SingleBranch so the server picks the default branch.
	candidates := []plumbing.ReferenceName{
		plumbing.NewTagReferenceName(ref),
		plumbing.NewRemoteReferenceName("origin", ref),
		plumbing.ReferenceName(ref), // already a full refspec (e.g. "refs/heads/main")
	}

	var (
		repo *git.Repository
		err  error
	)
	for _, refName := range candidates {
		opts := &git.CloneOptions{
			URL:           cloneURL,
			Depth:         1,
			SingleBranch:  true,
			ReferenceName: refName,
			Tags:          git.NoTags,
			Auth:          auth,
		}
		// Clean up any partial clone from a previous attempt.
		_ = os.RemoveAll(destDir)
		repo, err = git.PlainCloneContext(ctx, destDir, false, opts)
		if err == nil {
			break
		}
	}
	if err != nil {
		return "", err
	}

	head, err := repo.Head()
	if err != nil {
		return "", fmt.Errorf("resolve HEAD: %w", err)
	}
	return head.Hash().String(), nil
}

// sanitizeRef replaces characters that are invalid in directory names.
func sanitizeRef(ref string) string {
	return strings.NewReplacer("/", "-", ":", "-").Replace(ref)
}
