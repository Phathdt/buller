package keys_test

import (
	"testing"

	"github.com/phathdt/buller/internal/llm/keys"
	"github.com/stretchr/testify/require"
)

func TestEnvKeyStore_KnownProvider(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test-key")

	store := keys.NewEnvKeyStore()
	got, err := store.Get("anthropic")
	require.NoError(t, err)
	require.Equal(t, "sk-ant-test-key", got)
}

func TestEnvKeyStore_OpenAI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-test-key")

	store := keys.NewEnvKeyStore()
	got, err := store.Get("openai")
	require.NoError(t, err)
	require.Equal(t, "sk-openai-test-key", got)
}

func TestEnvKeyStore_EmptyEnvVar(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")

	store := keys.NewEnvKeyStore()
	_, err := store.Get("anthropic")
	require.Error(t, err)
	require.Contains(t, err.Error(), "ANTHROPIC_API_KEY")
}

func TestEnvKeyStore_UnknownProvider(t *testing.T) {
	store := keys.NewEnvKeyStore()
	_, err := store.Get("does-not-exist")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown provider")
}
