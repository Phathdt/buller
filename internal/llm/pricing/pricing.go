// Package pricing computes per-request USD cost from token counts using a
// hardcoded per-model rate table.
package pricing

// Pricing holds per-million-token rates for one model (USD).
type Pricing struct {
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheWritePerMTok float64
	CacheReadPerMTok  float64
}

// modelPricing maps exact upstream model IDs to their rates, USD per million
// tokens.
var modelPricing = map[string]Pricing{
	"claude-fable-5-2":  {InputPerMTok: 8, OutputPerMTok: 40, CacheWritePerMTok: 10, CacheReadPerMTok: 0.20},
	"claude-opus-5-5":   {InputPerMTok: 4, OutputPerMTok: 20, CacheWritePerMTok: 5, CacheReadPerMTok: 0.20},
	"claude-sonnet-5-5": {InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.10},
	"claude-haiku-5-5":  {InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheWritePerMTok: 0.125, CacheReadPerMTok: 0.01},
	"claude-opus-5":     {InputPerMTok: 5, OutputPerMTok: 25, CacheWritePerMTok: 6.25, CacheReadPerMTok: 0.50},
	"claude-opus-4-8":   {InputPerMTok: 5, OutputPerMTok: 25, CacheWritePerMTok: 6.25, CacheReadPerMTok: 0.50},
	"claude-opus-4-7":   {InputPerMTok: 5, OutputPerMTok: 25, CacheWritePerMTok: 6.25, CacheReadPerMTok: 0.50},
	"claude-opus-4-6":   {InputPerMTok: 5, OutputPerMTok: 25, CacheWritePerMTok: 6.25, CacheReadPerMTok: 0.50},
	"claude-sonnet-5":   {InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.20},
	"claude-sonnet-4-6": {InputPerMTok: 3, OutputPerMTok: 15, CacheWritePerMTok: 3.75, CacheReadPerMTok: 0.30},
	"claude-haiku-4-5":  {InputPerMTok: 1, OutputPerMTok: 5, CacheWritePerMTok: 1.25, CacheReadPerMTok: 0.10},
}

// PriceForModel returns the Pricing for the given model ID.
// Returns (Pricing{}, false) when the model is not in the table.
func PriceForModel(model string) (Pricing, bool) {
	p, ok := modelPricing[model]
	if !ok {
		return Pricing{}, false
	}
	return p, true
}

// Calculate returns the total cost in USD for one request.
// Token counts are whole tokens; rates are per million.
func Calculate(p Pricing, inputTokens, outputTokens, cacheWriteTokens, cacheReadTokens int) float64 {
	return float64(inputTokens)*p.InputPerMTok/1_000_000 +
		float64(outputTokens)*p.OutputPerMTok/1_000_000 +
		float64(cacheWriteTokens)*p.CacheWritePerMTok/1_000_000 +
		float64(cacheReadTokens)*p.CacheReadPerMTok/1_000_000
}
