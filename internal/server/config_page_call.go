package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/transport"
)

type discardRaw struct{}

func (discardRaw) WriteRaw([]byte) (string, error) { return "preview", nil }

func (b configPageBackend) Call(ctx context.Context, req configui.CallRequest) (configui.CallResult, error) {
	req.Server = b.s.savedServerName(req.Server)
	u, args, err := b.s.previewTarget(req)
	if err != nil {
		return configui.CallResult{}, err
	}
	session := newSession(b.s.clock)
	defer session.Close()
	raw, latencyMs, err := b.s.dispatchRaw(
		ctx,
		dispatchParams{Upstream: u, Tool: req.Tool, Params: args, Session: session},
	)
	u.totalLatencyMs.Add(latencyMs)
	received := resultForClient(raw, nil)
	if errors.Is(err, invoke.ErrToolReturnedError) {
		return callResult(raw, received), nil
	}
	if err != nil {
		return configui.CallResult{}, transport.RedactedError(err)
	}
	agent, err := b.s.shapeForAgent(agentShape{
		Raw: received, ProjCfg: b.s.resolveProjection(req.Server, req.Tool, session), Writer: discardRaw{},
		Server: req.Server, Tool: req.Tool,
	})
	if err != nil {
		return configui.CallResult{}, err
	}
	return callResult(raw, agent), nil
}

func (s *Server) previewTarget(req configui.CallRequest) (*upstreamServer, map[string]any, error) {
	u := s.upstreams.get(req.Server)
	if u == nil {
		return nil, nil, fmt.Errorf("%s is no longer in mini: %w", req.Server, configui.ErrUnknownServer)
	}
	if !u.offers(req.Tool) {
		return nil, nil, fmt.Errorf("%s offers no tool %q: %w", req.Server, req.Tool, configui.ErrUnknownTool)
	}
	parsed, err := parseProxyRequest(req.Arguments)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", configui.ErrBadArguments, err)
	}
	return u, parsed.Args, nil
}

func callResult(raw, agent json.RawMessage) configui.CallResult {
	return configui.CallResult{
		Raw:         raw,
		Agent:       agent,
		RawTokens:   response.EstimateTokensRaw(raw),
		AgentTokens: response.EstimateTokensRaw(agent),
	}
}
