package router

import (
	"context"
	"errors"
	"testing"
)

func TestRouterRanksAvailableProfiles(t *testing.T) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()

	dec, err := rt.RankAdvanced(ctx, RouteRequest{RequiredCapabilities: []string{"code"}, MinContext: 32000})
	if err != nil {
		t.Fatalf("Route: %v", err)
	}
	if len(dec) == 0 || dec[0].Provider == "" || dec[0].Model == "" {
		t.Fatalf("expected valid route decision, got %+v", dec)
	}
	if dec[0].Score <= 0 || dec[0].Score > 1.0 {
		t.Fatalf("unexpected score: %f", dec[0].Score)
	}
	if len(dec[0].Reasons) == 0 {
		t.Fatal("expected structured reasons")
	}
}

func TestRouterContextRequirementFilter(t *testing.T) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()

	// Require 500,000 tokens context -> Only Gemini (1,000,000) is eligible
	dec, err := rt.RankAdvanced(ctx, RouteRequest{
		RequiredCapabilities: []string{"code"},
		MinContext:           500000,
	})
	if err != nil {
		t.Fatalf("expected agy route, got error: %v", err)
	}
	if dec[0].Provider != "agy" {
		t.Fatalf("expected agy to win for 500k context, got %s", dec[0].Provider)
	}

	// Require 2,000,000 tokens context -> ErrContextTooSmall
	_, err = rt.RankAdvanced(ctx, RouteRequest{
		MinContext: 2000000,
	})
	if !errors.Is(err, ErrContextTooSmall) {
		t.Fatalf("expected ErrContextTooSmall, got %v", err)
	}
}

func TestRouterCapabilityFilter(t *testing.T) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()

	// Require "long-context" capability -> Only Gemini matches
	dec, err := rt.RankAdvanced(ctx, RouteRequest{
		RequiredCapabilities: []string{"long-context"},
		MinContext:           10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec[0].Provider != "agy" {
		t.Fatalf("expected agy, got %s", dec[0].Provider)
	}

	// Require non-existent capability -> ErrCapabilityMismatch
	_, err = rt.RankAdvanced(ctx, RouteRequest{
		RequiredCapabilities: []string{"non-existent-capability-xyz"},
	})
	if !errors.Is(err, ErrCapabilityMismatch) {
		t.Fatalf("expected ErrCapabilityMismatch, got %v", err)
	}
}

func TestRouterLocalityPreference(t *testing.T) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()

	dec, err := rt.RankAdvanced(ctx, RouteRequest{
		RequiredCapabilities: []string{"code"},
		MinContext:           16000,
		PreferLocal:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec[0].Provider != "opencode" {
		t.Fatalf("expected opencode to win with PreferLocal: true, got %s", dec[0].Provider)
	}
}

func TestRouterPinningAndDisabling(t *testing.T) {
	rt := NewRouterWithProfiles(testProfiles())
	ctx := context.Background()

	// 1. Pin provider to codex
	dec, err := rt.RankAdvanced(ctx, RouteRequest{
		PinProvider: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec[0].Provider != "codex" {
		t.Fatalf("expected pinned provider codex, got %s", dec[0].Provider)
	}

	// 2. Disable codex and claude -> Next best wins
	dec, err = rt.RankAdvanced(ctx, RouteRequest{
		DisabledProviders: []string{"codex", "claude"},
		MinContext:        16000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec[0].Provider == "codex" || dec[0].Provider == "claude" {
		t.Fatalf("disabled provider was selected: %s", dec[0].Provider)
	}
}

func TestRouterDynamicProfileUpdate(t *testing.T) {
	rt := NewRouterWithProfiles([]ModelProfile{
		{Provider: "custom-ollama", Model: "deepseek-coder", Capabilities: []string{"code"}, MaxContext: 64000, CostClass: "FREE", LatencyClass: "FAST", Available: true},
	})
	ctx := context.Background()

	dec, err := rt.RankAdvanced(ctx, RouteRequest{RequiredCapabilities: []string{"code"}, MinContext: 16000})
	if err != nil {
		t.Fatal(err)
	}
	if dec[0].Provider != "custom-ollama" || dec[0].Model != "deepseek-coder" {
		t.Fatalf("expected custom profile to be chosen, got: %+v", dec)
	}
}

func testProfiles() []ModelProfile {
	return []ModelProfile{
		{Provider: "codex", Model: "gpt-4o", Capabilities: []string{"code", "refactor"}, MaxContext: 128000, CostClass: "MEDIUM", LatencyClass: "LOW", Available: true},
		{Provider: "claude", Model: "claude-3-5-sonnet", Capabilities: []string{"code", "reasoning", "refactor"}, MaxContext: 200000, CostClass: "HIGH", LatencyClass: "LOW", Available: true},
		{Provider: "agy", Model: "gemini-3.8-flash-high", Capabilities: []string{"code", "long-context", "reasoning"}, MaxContext: 1000000, CostClass: "MEDIUM", LatencyClass: "MEDIUM", Available: true},
		{Provider: "opencode", Model: "qwen2.5-coder", Capabilities: []string{"code", "local", "refactor"}, MaxContext: 32000, CostClass: "FREE", LatencyClass: "FAST", Available: true, LocalOnly: true},
	}
}
