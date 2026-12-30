package providers

import "math"

// Price is a model's list price in USD per million tokens.
type Price struct {
	InputUSDPerMTok  float64
	OutputUSDPerMTok float64
}

// PriceTable holds default list prices for common models. Unknown models price
// at zero. Sources are public list prices and are only an estimate; a real
// deployment can adjust this table without changing call sites.
var PriceTable = map[string]Price{
	// OpenAI
	"gpt-4o-mini":  {InputUSDPerMTok: 0.15, OutputUSDPerMTok: 0.60},
	"gpt-4o":       {InputUSDPerMTok: 2.50, OutputUSDPerMTok: 10.00},
	"gpt-4.1":      {InputUSDPerMTok: 2.00, OutputUSDPerMTok: 8.00},
	"gpt-4.1-mini": {InputUSDPerMTok: 0.40, OutputUSDPerMTok: 1.60},
	"gpt-5":        {InputUSDPerMTok: 1.25, OutputUSDPerMTok: 10.00},
	"gpt-5-mini":   {InputUSDPerMTok: 0.25, OutputUSDPerMTok: 2.00},
	"gpt-5-codex":  {InputUSDPerMTok: 1.25, OutputUSDPerMTok: 10.00},
	// Anthropic
	"claude-3-5-haiku":  {InputUSDPerMTok: 0.80, OutputUSDPerMTok: 4.00},
	"claude-3-5-sonnet": {InputUSDPerMTok: 3.00, OutputUSDPerMTok: 15.00},
	"claude-haiku-4-5":  {InputUSDPerMTok: 1.00, OutputUSDPerMTok: 5.00},
	"claude-sonnet-4-5": {InputUSDPerMTok: 3.00, OutputUSDPerMTok: 15.00},
	"claude-opus-4-1":   {InputUSDPerMTok: 15.00, OutputUSDPerMTok: 75.00},
}

// PriceFor returns the configured price for model.
func PriceFor(model string) (Price, bool) {
	p, ok := PriceTable[model]
	return p, ok
}

// ComputeCost returns the estimated cost in micro-USD (1e-6 USD) for a call.
// Unknown models and non-positive token counts yield zero.
func ComputeCost(model string, inputTokens, outputTokens int) int64 {
	p, ok := PriceTable[model]
	if !ok {
		return 0
	}
	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	// USD per token * tokens * 1e6 micro-USD per USD
	// = (USD per Mtok) * tokens.
	micro := float64(inputTokens)*p.InputUSDPerMTok + float64(outputTokens)*p.OutputUSDPerMTok
	if micro <= 0 {
		return 0
	}
	return int64(math.Round(micro))
}
