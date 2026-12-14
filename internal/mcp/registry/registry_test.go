package registry_test

import (
	"encoding/json"
	"testing"

	"github.com/phathdt/buller/internal/mcp/protocol"
	"github.com/phathdt/buller/internal/mcp/registry"
	"github.com/stretchr/testify/require"
)

func githubTools() []protocol.Tool {
	schema := json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`)
	return []protocol.Tool{
		{Name: "create_pull_request", Description: "Open a PR", InputSchema: schema},
		{Name: "get_file_contents", Description: "Read a file"},
		{Name: "create_issue", Description: "Open an issue"},
	}
}

func TestRegister_NamespacesTools(t *testing.T) {
	r := registry.New()
	r.Register("github", githubTools())

	entry, ok := r.Lookup("github__create_pull_request")
	require.True(t, ok)
	require.Equal(t, "github", entry.Provider)
	require.Equal(t, "create_pull_request", entry.UpstreamName)
	require.Equal(t, "github__create_pull_request", entry.Definition.Name)
	require.Equal(t, "Open a PR", entry.Definition.Description)
}

func TestLookup_MissingTool(t *testing.T) {
	r := registry.New()
	_, ok := r.Lookup("github__nonexistent")
	require.False(t, ok)
}

func TestListForProviders_FiltersToAllowed(t *testing.T) {
	r := registry.New()
	r.Register("github", githubTools())
	r.Register("jira", []protocol.Tool{{Name: "create_issue", Description: "Jira issue"}})

	tools := r.ListForProviders([]string{"github"})
	require.Len(t, tools, 3)
	for _, tool := range tools {
		require.Contains(t, tool.Name, "github__")
	}
}

func TestListForProviders_EmptyAllowed(t *testing.T) {
	r := registry.New()
	r.Register("github", githubTools())
	tools := r.ListForProviders([]string{})
	require.Empty(t, tools)
}

func TestListForProviders_MultipleProviders(t *testing.T) {
	r := registry.New()
	r.Register("github", githubTools())
	r.Register("jira", []protocol.Tool{
		{Name: "create_issue"},
		{Name: "get_issue"},
	})

	tools := r.ListForProviders([]string{"github", "jira"})
	require.Len(t, tools, 5)
}

func TestRegister_Idempotent_Overwrite(t *testing.T) {
	r := registry.New()
	r.Register("github", []protocol.Tool{{Name: "get_file_contents", Description: "v1"}})
	r.Register("github", []protocol.Tool{{Name: "get_file_contents", Description: "v2"}})

	entry, ok := r.Lookup("github__get_file_contents")
	require.True(t, ok)
	require.Equal(t, "v2", entry.Definition.Description)
}

func TestListForProviders_DeterministicOrder(t *testing.T) {
	r := registry.New()
	r.Register("github", githubTools())

	var first []protocol.Tool
	for i := range 20 {
		got := r.ListForProviders([]string{"github"})
		if i == 0 {
			first = got
			continue
		}
		require.Equal(t, first, got, "iteration %d produced a different tool order", i)
	}

	names := make([]string, len(first))
	for i, tool := range first {
		names[i] = tool.Name
	}
	require.IsIncreasing(t, names)
}

func TestIsWriteOp(t *testing.T) {
	cases := []struct {
		name  string
		write bool
	}{
		{"create_pull_request", true},
		{"update_file", true},
		{"delete_branch", true},
		{"push_commit", true},
		{"merge_pull_request", true},
		{"send_message", true},
		{"add_comment", true},
		{"add_labels", true},
		{"edit_issue", true},
		{"close_issue", true},
		{"remove_assignee", true},
		{"get_file_contents", false},
		{"list_issues", false},
		{"search_code", false},
		{"list_branches", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.write, registry.IsWriteOp(c.name), "tool: %s", c.name)
		})
	}
}

func TestAllowedProviders(t *testing.T) {
	require.True(t, registry.AllowedProviders([]string{"github", "jira"}, "github"))
	require.False(t, registry.AllowedProviders([]string{"jira"}, "github"))
	require.False(t, registry.AllowedProviders(nil, "github"))
}
