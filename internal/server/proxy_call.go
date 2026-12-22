package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/toolresult"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) routeProxyTool(ctx context.Context, call toolCallRequest, session *Session) (any, error) {
	switch call.Name {
	case "config":
		return s.handleConfigure(ctx, call.Arguments, session)
	case "read":
		return s.handleRead(ctx, call.Arguments)
	default:
		return s.handleProxyCall(ctx, call, session)
	}
}

func (s *Server) handleProxyCall(ctx context.Context, call toolCallRequest, session *Session) (any, error) {
	server, tool, err := parseProxyToolName(call.Name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidParams, err)
	}
	upstream, entry, err := s.lookupCallTarget(server, tool)
	if notReady := (errServerNotReady{}); errors.As(err, &notReady) {
		return notReady.env, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidParams, err)
	}
	req, err := parseProxyRequest(call.Arguments)
	if err != nil {
		return nil, err
	}
	return s.proxyCallUpstream(ctx, proxyCallParams{
		Upstream: upstream,
		Server:   server,
		Tool:     entry.ToolName.UpstreamName,
		Params:   req.Args,
		Entry:    entry,
		Session:  session,
		Controls: req.Controls,
		MRTR:     call.mrtr(),
	})
}

func (s *Server) lookupCallTarget(server, tool string) (*upstreamServer, *registry.ToolEntry, error) {
	// Before the permission check: a server replaced after this refuses the call, so it can't reach a replacement
	// that has the tool disabled.
	upstream, upstreamErr := s.getUpstream(server)
	entry, err := s.lookupTool(server, tool)
	if err != nil {
		return nil, nil, err
	}
	return upstream, entry, upstreamErr
}

type proxyRequest struct {
	Args     map[string]any
	Controls proxyControls
}

type projectionMode string

const (
	projectionDefault projectionMode = "default"
	projectionRaw     projectionMode = "raw"
)

func (m projectionMode) Valid() bool {
	return m == "" || m == projectionDefault || m == projectionRaw
}

type proxyControls struct {
	Projection projectionMode
}

func parseProxyRequest(raw json.RawMessage) (proxyRequest, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return proxyRequest{Args: map[string]any{}}, nil
	}
	args, err := decodeProxyArgs(raw)
	if err != nil {
		return proxyRequest{}, err
	}
	controls, err := extractProxyControls(args["__mini"])
	if err != nil {
		return proxyRequest{}, err
	}
	delete(args, "__mini")
	return proxyRequest{Args: args, Controls: controls}, nil
}

func decodeProxyArgs(raw json.RawMessage) (map[string]any, error) {
	var args map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&args); err != nil {
		return nil, fmt.Errorf("%w: arguments must be an object: %w", errInvalidParams, err)
	}
	if args == nil {
		args = map[string]any{}
	}
	return args, nil
}

func extractProxyControls(value any) (proxyControls, error) {
	if value == nil {
		return proxyControls{}, nil
	}
	if err := rejectUnknownControls(value); err != nil {
		return proxyControls{}, err
	}
	var c struct {
		Projection projectionMode `json:"projection"`
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return proxyControls{}, fmt.Errorf("%w: __mini must be an object: %w", errInvalidParams, err)
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return proxyControls{}, fmt.Errorf("%w: __mini must be an object: %w", errInvalidParams, err)
	}
	if !c.Projection.Valid() {
		return proxyControls{}, fmt.Errorf(
			"%w: __mini.projection must be \"default\" or \"raw\", got %q",
			errInvalidParams,
			c.Projection,
		)
	}
	return proxyControls{Projection: c.Projection}, nil
}

// A misspelled control would otherwise be ignored and the agent would get trimmed data it asked not to get.
func rejectUnknownControls(value any) error {
	controls, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	for key := range controls {
		if key != "projection" {
			return fmt.Errorf("%w: unknown __mini key %q; the only key is \"projection\"", errInvalidParams, key)
		}
	}
	return nil
}

type proxyCallParams struct {
	Upstream *upstreamServer
	Server   string
	Tool     string
	Params   map[string]any
	Entry    *registry.ToolEntry
	Session  *Session
	Controls proxyControls
	MRTR     *transport.ToolCallMRTR
}

func (s *Server) proxyCallUpstream(ctx context.Context, p proxyCallParams) (any, error) {
	raw, latencyMs, toolErr := s.dispatchRaw(
		ctx,
		dispatchParams{Upstream: p.Upstream, Tool: p.Tool, Args: p.Params, Session: p.Session, MRTR: p.MRTR},
	)
	raw = resultForClient(raw, p.MRTR)
	if errors.Is(toolErr, invoke.ErrInputRequired) && p.MRTR != nil {
		p.Session.recordCall(latencyMs, 0, false)
		return upstreamResult(raw), nil
	}
	if toolErr != nil {
		p.Session.recordCall(latencyMs, 0, true)
		return proxyToolFailure(p, raw, toolErr)
	}
	return s.proxyRespond(proxyReply{Call: p, Raw: raw, LatencyMs: latencyMs})
}

func (s *Server) proxyRespond(reply proxyReply) (any, error) {
	reply.ProjCfg = s.proxyProjectionConfig(reply.Call)
	out, err := s.proxyResultBytes(reply)
	if err != nil {
		return nil, err
	}
	saved := int64(response.EstimateTokensRaw(reply.Raw) - response.EstimateTokensRaw(out))
	reply.Call.Upstream.recordTokensSaved(reply.Call.Session, reply.LatencyMs, saved)
	return upstreamResult(out), nil
}

type proxyReply struct {
	Call      proxyCallParams
	Raw       json.RawMessage
	LatencyMs int64
	ProjCfg   *config.ProjectionConfig
}

func proxyToolFailure(call proxyCallParams, raw json.RawMessage, toolErr error) (any, error) {
	if call.MRTR != nil {
		if rpcErr := missingCapabilityError(toolErr); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if errors.Is(toolErr, invoke.ErrToolReturnedError) {
		return upstreamResult(raw), nil
	}
	return response.BuildError(
		response.BuildErrorParams{Code: "tool_error", Message: transport.RedactedError(toolErr).Error()},
	), nil
}

func (s *Server) proxyProjectionConfig(p proxyCallParams) *config.ProjectionConfig {
	if p.Controls.Projection == projectionRaw {
		return nil
	}
	return s.resolveProjection(p.Entry.Server, p.Tool, p.Session)
}

func (s *Server) proxyResultBytes(r proxyReply) (json.RawMessage, error) {
	if r.Call.Controls.Projection == projectionRaw {
		return r.Raw, nil
	}
	return s.shapeForAgent(agentShape{
		Raw: r.Raw, ProjCfg: r.ProjCfg, Writer: s.store, Server: r.Call.Server, Tool: r.Call.Tool,
	})
}

type agentShape struct {
	Raw          json.RawMessage
	ProjCfg      *config.ProjectionConfig
	Writer       toolresult.RawWriter
	Server, Tool string
}

func (s *Server) shapeForAgent(p agentShape) (json.RawMessage, error) {
	shaped, err := toolresult.Shape(toolresult.ShapeParams{
		Raw: p.Raw, Projection: p.ProjCfg, Defaults: s.projDefaults, Writer: p.Writer,
	})
	if err != nil {
		return nil, err
	}
	if !s.usesToon(p.ProjCfg) {
		return shaped.Raw, nil
	}
	return shaped.Toon(s.logger.With("server", p.Server, "tool", p.Tool))
}

func resultForClient(raw json.RawMessage, mrtr *transport.ToolCallMRTR) json.RawMessage {
	if mrtr == nil {
		return toolresult.LegacyStructuredContent(raw)
	}
	return raw
}

type upstreamResult json.RawMessage

func (r upstreamResult) MarshalJSON() ([]byte, error) { return []byte(r), nil }

func (s *Server) usesToon(projCfg *config.ProjectionConfig) bool {
	return config.EffectiveFormat("", config.ProjectionFormat(projCfg), s.cfg.ResponseFormat) == config.FormatToon
}

func parseProxyToolName(name string) (server, tool string, err error) {
	idx := strings.Index(name, "__")
	if idx < 0 {
		return "", "", fmt.Errorf("unknown proxy tool: %q (expected server__tool format)", name)
	}
	s, t := name[:idx], name[idx+2:]
	if s == "" || t == "" {
		return "", "", fmt.Errorf("invalid proxy tool name %q: server and tool must both be non-empty", name)
	}
	return s, t, nil
}

func (s *Server) resolveProjection(server, tool string, session *Session) *config.ProjectionConfig {
	if p := session.Projection(toolFullName(server, tool)); p != nil {
		return p
	}
	return s.projections.ruleForTool(server, tool)
}
