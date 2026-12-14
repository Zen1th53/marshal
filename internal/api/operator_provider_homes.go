package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const operatorProviderHomesPath = "/v1/operator/provider-homes"

// WithProviderHomes installs the owner-only handshake before the server starts.
func (s *Server) WithProviderHomes(runtimeDir string, homes *centreproc.HomeRestart) *Server {
	s.homeRestart, s.homeRestartRuntimeDir = homes, runtimeDir
	return s
}

func (s *Server) providerHomeRoutes(mux *http.ServeMux, credential *workerlaunch.Credential) {
	handle := s.handle(func(_ context.Context, r *http.Request) (any, error) {
		if s.homeRestart == nil {
			return nil, model.ErrUnavailable
		}
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		if r.Method == http.MethodGet {
			return s.homeRestart.State(), nil
		}
		var request struct {
			Homes    workerenv.ProviderHomes
			Decision *centreproc.HomeRestartDecision
		}
		if err := decode(r, &request); err != nil {
			return nil, err
		}
		if request.Decision != nil && request.Homes == nil {
			if err := s.homeRestart.Decide(*request.Decision); err != nil {
				return nil, fmt.Errorf("%w: %v", model.ErrConflict, err)
			}
			return s.homeRestart.State(), nil
		}
		if request.Decision != nil || !request.Homes.Valid() {
			return nil, model.ErrInvalid
		}
		return s.homeRestart.Offer(request.Homes), nil
	})
	mux.HandleFunc("GET "+operatorProviderHomesPath, handle)
	mux.HandleFunc("POST "+operatorProviderHomesPath, handle)
}

func (c *Client) OperatorProviderHomes(ctx context.Context) (centreproc.HomeRestartState, error) {
	var state centreproc.HomeRestartState
	_, err := c.do(ctx, http.MethodGet, operatorProviderHomesPath, nil, &state)
	return state, err
}

func (c *Client) OfferProviderHomes(ctx context.Context, homes workerenv.ProviderHomes) (centreproc.HomeRestartState, error) {
	var state centreproc.HomeRestartState
	_, err := c.do(ctx, http.MethodPost, operatorProviderHomesPath, struct {
		Homes workerenv.ProviderHomes
	}{homes}, &state)
	return state, err
}

func (c *Client) DecideProviderHomes(ctx context.Context, decision centreproc.HomeRestartDecision) (centreproc.HomeRestartState, error) {
	var state centreproc.HomeRestartState
	_, err := c.do(ctx, http.MethodPost, operatorProviderHomesPath, struct {
		Decision centreproc.HomeRestartDecision
	}{decision}, &state)
	return state, err
}
