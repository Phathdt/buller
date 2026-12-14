package pricing_test

import (
	"testing"

	"github.com/phathdt/buller/internal/llm/pricing"
	"github.com/stretchr/testify/require"
)

func TestPriceForModel_KnownModel(t *testing.T) {
	p, ok := pricing.PriceForModel("claude-opus-5-5")
	require.True(t, ok)
	require.Equal(t, pricing.Pricing{InputPerMTok: 4, OutputPerMTok: 20, CacheWritePerMTok: 5, CacheReadPerMTok: 0.20}, p)
}

func TestPriceForModel_UnknownModel(t *testing.T) {
	p, ok := pricing.PriceForModel("gpt-99")
	require.False(t, ok)
	require.Equal(t, pricing.Pricing{}, p)
}

func TestPriceForModel_AllModelsPresent(t *testing.T) {
	models := []string{
		"claude-fable-5-2",
		"claude-opus-5-5",
		"claude-sonnet-5-5",
		"claude-haiku-5-5",
		"claude-opus-5",
		"claude-opus-4-8",
		"claude-opus-4-7",
		"claude-opus-4-6",
		"claude-sonnet-5",
		"claude-sonnet-4-6",
		"claude-haiku-4-5",
	}
	for _, m := range models {
		p, ok := pricing.PriceForModel(m)
		require.True(t, ok, "model %s missing from pricing table", m)
		require.NotZero(t, p)
	}
}

func TestCalculate_NonZeroTokens(t *testing.T) {
	p, ok := pricing.PriceForModel("claude-opus-5-5")
	require.True(t, ok)

	// 1M input at $4/MTok = $4, 1M output at $20/MTok = $20.
	cost := pricing.Calculate(p, 1_000_000, 1_000_000, 0, 0)
	require.InDelta(t, 24.0, cost, 1e-9)

	// Smaller counts scale linearly: 100k input + 50k output = $0.4 + $1.0.
	cost = pricing.Calculate(p, 100_000, 50_000, 0, 0)
	require.InDelta(t, 1.4, cost, 1e-9)
}

func TestCalculate_ZeroTokens(t *testing.T) {
	p, _ := pricing.PriceForModel("claude-sonnet-5-5")
	cost := pricing.Calculate(p, 0, 0, 0, 0)
	require.Equal(t, 0.0, cost)
}

func TestCalculate_CacheOnly(t *testing.T) {
	p, ok := pricing.PriceForModel("claude-sonnet-5-5")
	require.True(t, ok)

	// 1M cache-write at $2.50/MTok plus 1M cache-read at $0.10/MTok.
	cost := pricing.Calculate(p, 0, 0, 1_000_000, 1_000_000)
	require.InDelta(t, 2.60, cost, 1e-9)
}
