package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

type daemonConnectParams struct {
	configDir string
	cfg       *config.Config
	sc        config.ServerConfig
	prepare   bool
	direct    bool
}

type daemonConn struct {
	socket, token string
	folder        string
	request       daemon.ServerRequest
	tools         []transport.ToolDefinition
}

func connectThroughDaemon(ctx context.Context, p daemonConnectParams) (transport.Connection, error) {
	folder, ok, err := daemonCandidate(ctx, p)
	if !ok || err != nil {
		return nil, err
	}
	token, tokenErr := daemon.ReadToken(p.configDir)
	settings, hashErr := p.sc.ConnectionHash(p.sc.AgentAdded && !p.cfg.DangerousAllowPrivateURLs)
	if tokenErr != nil || hashErr != nil {
		return nil, nil //nolint:nilerr // Preparation has not committed; unavailable sharing uses a direct connection.
	}
	c := &daemonConn{
		socket: daemon.SocketPath(p.configDir), token: token, folder: folder,
		request: daemon.ServerRequest{Server: p.sc.Name, Settings: settings, Prepare: p.prepare},
	}
	return c.prepare(ctx)
}

func daemonCandidate(ctx context.Context, p daemonConnectParams) (string, bool, error) {
	sc := p.sc
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if p.direct || sc.UnsetEnv != nil || !sc.IsEnabled() || sc.SessionMode == config.SessionModePerSession ||
		daemon.CheckSocketPath(p.configDir) != nil {
		return "", false, nil //nolint:nilerr // An ineligible daemon leaves direct dialing responsible for errors.
	}
	if !sc.IsHTTPTransport() {
		if err := invoke.CheckCommandPermission(p.cfg, sc); err != nil {
			return "", false, err
		}
	}
	folder, err := os.Getwd()
	if err != nil && !sc.IsHTTPTransport() {
		return "", false, nil
	}
	return folder, daemon.SocketHealthy(daemon.SocketPath(p.configDir)), ctx.Err()
}

func (c *daemonConn) prepare(ctx context.Context) (transport.Connection, error) {
	status, body, err := c.post(ctx, daemon.ServerToolsPath, c.request)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if status == http.StatusUnprocessableEntity {
		return nil, decodeCallError(body)
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(body, &c.tools) != nil {
		return nil, nil //nolint:nilerr // Preparation has not committed; unavailable sharing uses a direct connection.
	}
	return c, nil
}

func openCommandConnection(
	ctx context.Context,
	p daemonConnectParams,
	dial invoke.DialParams,
) (transport.Connection, transport.ToolList, error) {
	conn, err := connectThroughDaemon(ctx, p)
	if conn != nil {
		tools, listErr := conn.ListTools(ctx)
		return conn, tools, listErr
	}
	if err != nil {
		return nil, transport.ToolList{}, err
	}
	if !p.prepare {
		return invoke.Open(ctx, invoke.OpenParams{DialParams: dial})
	}
	conn, err = invoke.DialWithinHandshake(ctx, dial)
	return conn, transport.ToolList{}, err
}

func (c *daemonConn) ListTools(context.Context) (transport.ToolList, error) {
	return transport.ToolList{Tools: c.tools}, nil
}

func (c *daemonConn) Close() error { return nil }

func (c *daemonConn) Call(ctx context.Context, _ string, params json.RawMessage) (json.RawMessage, error) {
	req := c.request
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.UseNumber()
	if err := dec.Decode(&req.Call); err != nil {
		return nil, err
	}
	status, body, err := c.post(ctx, daemon.ServerCallPath, req)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case daemon.IsDialError(err):
		return nil, errors.New(daemon.CallNotSent)
	case err != nil:
		return nil, errors.New("lost mini before it answered; the call may have run, so check before you repeat it")
	case status == http.StatusOK:
		return body, nil
	case status == http.StatusUnprocessableEntity:
		return nil, decodeCallError(body)
	case status == http.StatusConflict:
		return nil, errors.New(daemon.CallNotSent)
	}
	return nil, errors.New("lost mini before it answered; the call may have run, so check before you repeat it")
}

func decodeCallError(body []byte) error {
	var failed daemon.ServerCallError
	if err := json.Unmarshal(body, &failed); err != nil {
		return fmt.Errorf("read mini's answer: %w", err)
	}
	if failed.RPCCode != 0 {
		return &transport.RPCError{Code: failed.RPCCode, Message: failed.Message}
	}
	return transport.RedactedError(errors.New(failed.Message))
}

func (c *daemonConn) post(ctx context.Context, path string, body daemon.ServerRequest) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost"+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set(daemon.FolderHeader, url.PathEscape(c.folder))
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := daemon.SocketClient(c.socket, 0).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close() //nolint:errcheck // the body read below is all that's needed
	answer, err := io.ReadAll(io.LimitReader(resp.Body, transport.MaxMessageBytes))
	return resp.StatusCode, answer, err
}
