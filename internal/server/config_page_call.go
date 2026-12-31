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
	if !runsPerFolder(u.cfg) {
		req.Folder = ""
	}
	session, err := b.s.folderCallSession(req.Folder)
	if err != nil {
		return configui.CallResult{}, fmt.Errorf(
			"the running mini isn't allowed to open %q. Run `mini daemon restart` in a terminal to give mini the terminal's access",
			req.Folder,
		)
	}
	defer session.Close()
	return b.previewCall(ctx, req.Server, dispatchParams{Upstream: u, Tool: req.Tool, Args: args, Session: session})
}

func (b configPageBackend) previewCall(
	ctx context.Context, server string, p dispatchParams,
) (configui.CallResult, error) {
	raw, _, err := b.s.dispatchRaw(ctx, p)
	received := resultForClient(raw, nil)
	if errors.Is(err, invoke.ErrToolReturnedError) {
		return callResult(raw, received), nil
	}
	if err != nil {
		return configui.CallResult{}, transport.RedactedError(err)
	}
	agent, err := b.s.shapeForAgent(agentShape{
		Raw: received, ProjCfg: b.s.resolveProjection(server, p.Tool, p.Session), Writer: discardRaw{},
		Server: server, Tool: p.Tool,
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
