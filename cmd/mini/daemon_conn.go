package main

import (
	"bytes"
	"cmp"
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
	invoke.DialParams
	noDaemon bool
}

const noDaemonHelp = "connect to the server from this terminal, with its environment, instead of through the mini daemon"

var errConnectDirectly = errors.New("the running mini can't take this command; connect directly")

const lostMiniAnswer = "lost mini before it answered; the call may have run, so check before you repeat it"

type daemonConn struct {
	socket, token string
	folder        string
	request       daemon.ServerToolRequest
}

func connectThroughDaemon(ctx context.Context, p daemonConnectParams) (*daemonConn, error) {
	folder, err := folderForDaemon(ctx, p)
	if err != nil {
		return nil, err
	}
	token, tokenErr := daemon.ReadToken(p.ConfigDir)
	settingsHash, hashErr := p.Server.ConnectionHash(p.Server.AgentAdded && !p.Config.DangerousAllowPrivateURLs)
	if tokenErr != nil || hashErr != nil {
		return nil, errConnectDirectly
	}
	return &daemonConn{
		socket: daemon.SocketPath(p.ConfigDir), token: token, folder: folder,
		request: daemon.ServerToolRequest{Server: p.Server.Name, SettingsHash: settingsHash},
	}, nil
}

func folderForDaemon(ctx context.Context, p daemonConnectParams) (string, error) {
	sc := p.Server
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if p.needsOwnConnection() || daemon.CheckSocketPath(p.ConfigDir) != nil {
		return "", errConnectDirectly
	}
	if !sc.IsHTTPTransport() {
		if err := invoke.CheckCommandPermission(p.Config, sc); err != nil {
			return "", err
		}
	}
	folder := daemonCallerFolder()
	if folder == "" && !sc.IsHTTPTransport() {
		return "", errConnectDirectly
	}
	if !daemon.SocketHealthy(daemon.SocketPath(p.ConfigDir)) {
		return "", cmp.Or(ctx.Err(), errConnectDirectly)
	}
	return folder, nil
}

func daemonCallerFolder() string {
	folder, _ := os.Getwd() //nolint:errcheck // An unavailable working directory leaves the folder unknown.
	return folder
}

func (p daemonConnectParams) needsOwnConnection() bool {
	sc := p.Server
	return p.noDaemon || sc.UnsetEnv != nil || !sc.IsEnabled() || sc.SessionMode == config.SessionModePerSession
}

func openForCall(ctx context.Context, p daemonConnectParams) (transport.Connection, error) {
	shared, err := connectThroughDaemon(ctx, p)
	if err == nil {
		_, err = shared.ask(ctx, daemon.ServerPreparePath)
	}
	if errors.Is(err, errConnectDirectly) {
		return invoke.DialWithinHandshake(ctx, p.DialParams)
	}
	if err != nil {
		return nil, err
	}
	return shared, nil
}

func openAndListTools(
	ctx context.Context,
	p daemonConnectParams,
) (transport.Connection, transport.ToolList, error) {
	shared, err := connectThroughDaemon(ctx, p)
	var tools transport.ToolList
	if err == nil {
		tools, err = shared.ListTools(ctx)
	}
	if errors.Is(err, errConnectDirectly) {
		return invoke.Open(ctx, invoke.OpenParams{DialParams: p.DialParams})
	}
	if err != nil {
		return nil, transport.ToolList{}, err
	}
	return shared, tools, nil
}

func (c *daemonConn) ListTools(ctx context.Context) (transport.ToolList, error) {
	body, err := c.ask(ctx, daemon.ServerToolsPath)
	if err != nil {
		return transport.ToolList{}, err
	}
	var tools []transport.ToolDefinition
	if json.Unmarshal(body, &tools) != nil {
		return transport.ToolList{}, errConnectDirectly
	}
	return transport.ToolList{Tools: tools}, nil
}

func (c *daemonConn) ask(ctx context.Context, path string) ([]byte, error) {
	status, body, err := c.post(ctx, path, c.request)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case status == http.StatusUnprocessableEntity:
		return nil, decodeCallError(body)
	case err != nil || status != http.StatusOK:
		return nil, errConnectDirectly
	}
	return body, nil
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
	case transport.IsDialError(err):
		return nil, errors.New(daemon.CallNotSent)
	case err != nil:
		return nil, errors.New(lostMiniAnswer)
	case status == http.StatusOK:
		return body, nil
	case status == http.StatusUnprocessableEntity:
		return nil, decodeCallError(body)
	case status == http.StatusConflict:
		return nil, errors.New(daemon.CallNotSent)
	}
	return nil, errors.New(lostMiniAnswer)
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

func (c *daemonConn) post(ctx context.Context, path string, body daemon.ServerToolRequest) (int, []byte, error) {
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
