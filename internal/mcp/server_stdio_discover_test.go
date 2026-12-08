package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

func TestStdioServerDiscoverFallsBackToInitialize(t *testing.T) {
	s := &Server{}
	ctx := context.Background()
	resp := s.handleStdioRequest(ctx, jsonRPCRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "server/discover", Params: json.RawMessage(`{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`)})
	if resp.Error == nil || resp.Error.Code != -32601 || resp.Result != nil {
		t.Fatalf("server/discover = %+v, want -32601", resp)
	}
	resp = s.handleStdioRequest(ctx, jsonRPCRequest{JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "initialize", Params: json.RawMessage(`{"protocolVersion":"2025-06-18","clientInfo":{"name":"codex-mcp-client"}}`)})
	if resp.Error != nil {
		t.Fatalf("initialize error %+v", resp.Error)
	}
	res, ok := resp.Result.(map[string]any)
	if !ok || res["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize result = %+v", resp.Result)
	}
	if info, _ := res["serverInfo"].(map[string]string); info["name"] != "marshal-mcp-server" {
		t.Fatalf("serverInfo = %+v", res["serverInfo"])
	}
	if !s.codexClient {
		t.Fatal("codex client not noted")
	}
	if resp = s.handleStdioRequest(ctx, jsonRPCRequest{JSONRPC: "2.0", ID: json.RawMessage(`3`), Method: "tools/list"}); resp.Error != nil {
		t.Fatalf("tools/list error %+v", resp.Error)
	}
}
