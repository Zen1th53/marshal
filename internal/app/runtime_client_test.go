package app

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestClientRuntimeNeverTakesOwnership(t *testing.T) {
	repo := testgit.New(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	client, err := OpenWithOptions(t.Context(), repo.Path(), Options{ClientOnly: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.IsLifecycleOwner() {
		t.Fatal("client acquired lifecycle ownership without a host")
	}
	host, err := OpenWithOptions(t.Context(), repo.Path(), Options{RequireLifecycleOwner: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	host.Close()
	if client.IsLifecycleOwner() {
		t.Fatal("client took over after host exit")
	}
	replacement, err := OpenWithOptions(context.Background(), repo.Path(), Options{RequireLifecycleOwner: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	replacement.Close()
	if _, err := OpenWithOptions(t.Context(), repo.Path(), Options{ClientOnly: true, RequireLifecycleOwner: true}); err == nil {
		t.Fatal("contradictory ownership options accepted")
	}
}
