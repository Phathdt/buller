// Package registry maps namespaced tool names to their upstream provider and
// tool definitions. The namespace format is "{providerAlias}__{upstreamName}",
// e.g. "github__create_pull_request".
package registry

import (
	"slices"
	"strings"
	"sync"

	"github.com/phathdt/buller/internal/mcp/protocol"
)

// ToolEntry maps a namespaced tool name to its provider and upstream tool name.
type ToolEntry struct {
	Provider     string        // e.g. "github"
	UpstreamName string        // e.g. "create_pull_request"
	Definition   protocol.Tool // namespaced name, description, inputSchema
}

// ToolRegistry holds the complete set of tools registered from all providers.
// Register and ReplaceProvider are concurrency-safe; reads are guarded by a
// RWMutex so they can proceed in parallel with write operations performed by
// the config syncer.
type ToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]ToolEntry // key: "github__create_pull_request"
}

// New creates an empty ToolRegistry.
func New() *ToolRegistry {
	return &ToolRegistry{tools: make(map[string]ToolEntry)}
}

// Register adds tools from providerAlias, namespacing each as
// "{providerAlias}__{tool.Name}". Duplicate names are overwritten.
func (r *ToolRegistry) Register(providerAlias string, tools []protocol.Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerLocked(providerAlias, tools)
}

// registerLocked performs registration without acquiring the lock; callers
// must hold the write lock.
func (r *ToolRegistry) registerLocked(providerAlias string, tools []protocol.Tool) {
	for _, t := range tools {
		nsName := providerAlias + "__" + t.Name
		r.tools[nsName] = ToolEntry{
			Provider:     providerAlias,
			UpstreamName: t.Name,
			Definition: protocol.Tool{
				Name:        nsName,
				Description: t.Description,
				InputSchema: t.InputSchema,
			},
		}
	}
}

// ReplaceProvider atomically removes all existing tools for providerAlias and
// re-registers the new list. This is called by the config syncer after a
// successful Control Plane pull to keep the tool list current without
// restarting the gateway.
func (r *ToolRegistry) ReplaceProvider(providerAlias string, tools []protocol.Tool) {
	prefix := providerAlias + "__"

	r.mu.Lock()
	defer r.mu.Unlock()

	for k := range r.tools {
		if strings.HasPrefix(k, prefix) {
			delete(r.tools, k)
		}
	}
	r.registerLocked(providerAlias, tools)
}

// ListForProviders returns the namespaced tool definitions for every provider
// whose alias appears in allowed. Tools from providers not in allowed are
// excluded. The result order is deterministic: providers are visited in the
// order of allowed, and tools within each provider are sorted by name.
func (r *ToolRegistry) ListForProviders(allowed []string) []protocol.Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var out []protocol.Tool
	for _, alias := range allowed {
		prefix := alias + "__"
		var bucket []protocol.Tool
		for ns, entry := range r.tools {
			if strings.HasPrefix(ns, prefix) {
				bucket = append(bucket, entry.Definition)
			}
		}
		slices.SortFunc(bucket, func(a, b protocol.Tool) int {
			return strings.Compare(a.Name, b.Name)
		})
		out = append(out, bucket...)
	}
	return out
}

// Lookup returns the ToolEntry for a fully-namespaced tool name.
// The second return value is false when the name is not registered.
func (r *ToolRegistry) Lookup(namespacedName string) (ToolEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.tools[namespacedName]
	return e, ok
}

// IsWriteOp reports whether the upstream tool name represents a mutating
// operation. Write ops are identified by keyword presence in the name.
// This is used by the gateway to enforce tool_permissions["provider"] == "write"
// for callers that want to invoke a mutating tool.
func IsWriteOp(upstreamName string) bool {
	lower := strings.ToLower(upstreamName)
	for _, kw := range writeKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// writeKeywords is the static list of substrings that classify a tool as a
// write (mutating) operation. Any tool name containing one of these is treated
// as requiring tool_permissions["provider"] == "write" in the execution token.
var writeKeywords = []string{
	"create", "update", "delete", "push", "merge", "send",
	"add", "edit", "close", "remove", "label", "assign", "comment",
}

// AllowedProviders returns whether provider is in the allowed slice.
func AllowedProviders(allowed []string, provider string) bool {
	return slices.Contains(allowed, provider)
}
