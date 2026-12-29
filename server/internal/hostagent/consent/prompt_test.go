package consent

import (
	"context"
	"testing"
)

func TestGate(t *testing.T) {
	var g Gate
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	yes := func(context.Context) bool { return true }
	if g.Allow(ctx, func(context.Context) bool { return false }) || !g.Allow(ctx, yes) {
		t.Fatal("explicit choice")
	}
	if g.Allow(ctx, func(context.Context) bool {
		if g.Allow(ctx, yes) {
			t.Fatal("overlapping prompt")
		}
		cancel()
		return true
	}) || g.Allow(ctx, yes) {
		t.Fatal("cancelled request accepted")
	}
}
