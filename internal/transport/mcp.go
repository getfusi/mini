// Package transport speaks MCP's JSON-RPC to upstream servers over stdio and streamable HTTP.
package transport

import (
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/version"
)

const JsonRPCVersion = "2.0"

type Request struct {
	JsonRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JsonRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return e.Message }

// Notification is a JSON-RPC message with no ID (fire-and-forget).
type Notification struct {
	JsonRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type InitializeParams struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ClientInfo      ClientInfo     `json:"clientInfo"`
}

type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type InitializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      ServerInfo     `json:"serverInfo"`
	Instructions    string         `json:"instructions,omitempty"`
}

type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type ToolsListResult struct {
	Tools      []ToolDefinition `json:"tools"`
	NextCursor string           `json:"nextCursor,omitempty"`
	TTLMs      json.RawMessage  `json:"ttlMs,omitempty"`
}

type ToolCallParams struct {
	Name           string          `json:"name"`
	Arguments      map[string]any  `json:"arguments"`
	Meta           *RequestMeta    `json:"_meta,omitempty"`
	InputResponses json.RawMessage `json:"inputResponses,omitempty"`
	RequestState   json.RawMessage `json:"requestState,omitempty"`
}

type ToolCallResult struct {
	Content []ContentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
	// Servers SHOULD mirror StructuredContent as text in Content, but not all do:
	// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-06-18/server/tools.mdx#structured-content
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
}

// ContentItem holds only a content block's text: re-encoding one drops image, audio and resource fields.
type ContentItem struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	CodeHeaderMismatch                  = -32020
	CodeMissingRequiredClientCapability = -32021
	CodeUnsupportedProtocolVersion      = -32022
)

// NotificationInitialized is the method name sent after the initialize handshake.
const NotificationInitialized = "notifications/initialized"

// NotInitializedMessage keeps its wording: the proxy prefix-matches it in replies from a daemon of any version.
const NotInitializedMessage = "not initialized: send initialize first"

// NotificationToolsChanged is sent when the available tool set changes.
const NotificationToolsChanged = "notifications/tools/list_changed"

// NotificationCancelled is sent by either party to cancel an in-progress request.
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/utilities/cancellation.mdx
const NotificationCancelled = "notifications/cancelled"

type CancelledParams struct {
	RequestID json.RawMessage `json:"requestId"`
}

func newInitializeParams() InitializeParams {
	return InitializeParams{
		ProtocolVersion: LatestLegacyVersion,
		Capabilities:    map[string]any{},
		ClientInfo:      ClientInfo{Name: "mini", Version: version.Version},
	}
}

func parseInitializeResult(raw json.RawMessage) (InitializeResult, error) {
	var result InitializeResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return InitializeResult{}, fmt.Errorf("parse initialize: %w", err)
	}
	if !IsLegacyVersion(result.ProtocolVersion) {
		return InitializeResult{}, fmt.Errorf(
			"upstream negotiated unsupported protocol version %q",
			result.ProtocolVersion,
		)
	}
	return result, nil
}
