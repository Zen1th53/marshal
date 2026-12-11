//go:build !governed

package mcp

import (
	"context"
	"encoding/json"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/ratelimit"
)

// NewExtremeServer creates an MCP server with extreme role authorization and optional worker task scoping.
func NewExtremeServer(runtime *app.Runtime, role, workerTaskID string) *Server {
	return NewExtremeServerContext(context.Background(), runtime, role, workerTaskID)
}

// NewExtremeServerContext bounds the lookup that captures a worker's binding.
func NewExtremeServerContext(ctx context.Context, runtime *app.Runtime, role, workerTaskID string) *Server {
	server := &Server{
		runtime:     runtime,
		rateLimiter: ratelimit.NewRateLimiter(50, 100),

		role:            role,
		workerTaskID:    workerTaskID,
		scopedKnowledge: false,
	}
	if role == "worker" {
		server.workerBinding, server.workerBindingErr = runtime.BindWorkerKnowledge(ctx, workerTaskID)
	}
	return server
}

func (s *Server) callStdioProposal(ctx context.Context, req jsonRPCRequest) (jsonRPCResponse, bool) {
	resp := jsonRPCResponse{JSONRPC: "2.0", ID: req.ID}
	// MCP clients may send protocol metadata such as progressToken. It is
	// decoded only for envelope compatibility and never used as identity,
	// authorization, or tool arguments. The launch capability owns authority.
	var rawParams struct {
		Name      string                     `json:"name"`
		Arguments json.RawMessage            `json:"arguments"`
		Meta      map[string]json.RawMessage `json:"_meta,omitempty"`
	}
	if err := json.Unmarshal(req.Params, &rawParams); err != nil {
		resp.Error = &rpcErr{Code: -32602, Message: err.Error()}
		return resp, true
	}
	if liveProposalTool(rawParams.Name) {
		if err := proposalmcp.DecodeStrict(req.Params, &rawParams); err != nil {
			resp.Error = &rpcErr{Code: -32602, Message: "invalid live MCP JSON arguments"}
			return resp, true
		}
		if s.role != "marshal" || s.proposalCall == nil {
			resp.Error = &rpcErr{Code: -32000, Message: "live proposal authority unavailable"}
			return resp, true
		}
		if rawParams.Name == "marshal_project_contract_context" && !projectcontext.NativePlanningRPCIDValid(req.ID) {
			resp.Error = &rpcErr{Code: -32602, Message: "native context response ID must be a string or number encoded within 128 bytes"}
			return resp, true
		}
		if err := checkLiveSubmission(rawParams.Name, rawParams.Arguments); err != nil {
			resp.Error = toolError(rawParams.Name, err)
			return resp, true
		}
		result, err := s.proposalCall(ctx, rawParams.Name, rawParams.Arguments)
		if err != nil {
			// The Board already recorded the notice of a proposal it refused
			// at its inner cap; recording it here too would announce the
			// same refusal twice.
			if !boardRecordedLimit(err) {
				s.recordLimitError(ctx, rawParams.Name, err)
			}
			resp.Error = toolError(rawParams.Name, err)
			return resp, true
		}
		resp.Result = map[string]any{"content": s.marshalReplyContent(ctx, rawParams.Name, string(result))}
		if projectContractTool(rawParams.Name) {
			frame, err := json.Marshal(resp)
			wireLimit := 4096
			switch rawParams.Name {
			case "marshal_project_contract_context":
				wireLimit = projectcontext.NativePlanningRPCMaximumBytes
			case "marshal_project_contract_inventory":
				wireLimit = projectcontext.InventoryWireBytes
			case "marshal_architecture_at", "marshal_architecture_history", "marshal_architecture_conformance":
				// The runtime bounds these answers to 10 KiB of JSON
				// (BoundedArchitectureJSON) and sends them with a summary
				// line. Under the 4 KiB page budget meant for contract
				// pages, a conformance answer for a 38-part architecture
				// was refused whole and the check never ran.
				wireLimit = architectureWireBytes
			}
			if err != nil || len(frame)+1 > wireLimit {
				resp.Result = nil
				resp.Error = &rpcErr{Code: -32000, Message: "project contract inspection response exceeds complete wire budget; reduce page limit"}
				if err == nil {
					limit := model.Limit{Kind: "contract_wire", Subject: rawParams.Name + " response", ActualBytes: int64(len(frame) + 1), CapBytes: int64(wireLimit), Limited: true,
						Action: "Read a smaller page of the same revision: pass a lower limit, or a component, and continue with the returned cursor."}
					resp.Error.Data = &rpcErrData{Code: "limit_exceeded", Limit: &limit}
					s.recordLimitNotice(ctx, rawParams.Name, limit)
				}
			}
		}
		return resp, true
	}

	return resp, false
}

// boardRecordedLimit reports whether err is a live submission's inner-cap
// refusal, whose notice the Board records before it answers.
func boardRecordedLimit(err error) bool {
	limit, ok := model.LimitOf(err)
	return ok && (limit.Kind == proposalmcp.LimitKindProposal || limit.Kind == proposalmcp.LimitKindContract)
}
