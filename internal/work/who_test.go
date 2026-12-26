package work

import (
	"context"
	"testing"
)

func TestIdentity(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	if who := b.Identity(ctx); who != (Identity{}) {
		t.Errorf("%+v", who)
	}
	if b.SaveIdentity(ctx, "Somebody", "nowhere") == nil {
		t.Error("a wrong address was taken")
	}
	if err := b.SaveIdentity(ctx, "Somebody", "some@example.org"); err != nil || b.Identity(ctx) != (Identity{Name: "Somebody", Email: "some@example.org"}) {
		t.Errorf("%v %+v", err, b.Identity(ctx))
	}
}
