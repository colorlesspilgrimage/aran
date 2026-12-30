package providers

import (
	"context"
	"fmt"
	"time"
)

// Complete dispatches to the wire implementation for the gateway kind.
func (g *gateway) Complete(ctx context.Context, req Request) (Response, error) {
	start := time.Now()
	switch g.kind {
	case KindOpenAI, KindOpenAICompat:
		return g.completeOpenAI(ctx, req, start)
	case KindAnthropic, KindClaudeOAuth:
		return g.completeAnthropic(ctx, req, start)
	case KindCodexOAuth:
		return g.completeCodex(ctx, req, start)
	default:
		return Response{}, fmt.Errorf("providers: unsupported kind %q", g.kind)
	}
}
