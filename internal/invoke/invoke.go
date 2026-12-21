package invoke

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/transport"
)

type InvokeParams struct {
	Server    config.ServerConfig
	ConfigDir string
	Tool      string
	Params    map[string]any
	Conn      transport.Connection
	ProjCfg   *config.ProjectionConfig
	ProjDefs  *projection.Defaults
	Builder   *response.Builder
}

func Invoke(ctx context.Context, p InvokeParams) (*response.Envelope, error) {
	rawParams := InvokeRawParams{Conn: p.Conn, Server: p.Server, ConfigDir: p.ConfigDir, Tool: p.Tool, Params: p.Params}
	result, err := callTool(ctx, rawParams)
	if err != nil {
		return nil, err
	}
	extracted, err := ExtractContent(result)
	if err != nil {
		return nil, ExplainInputRequired(p.Server.Name, err)
	}
	return BuildEnvelope(BuildEnvelopeParams{
		Raw: extracted, ProjCfg: p.ProjCfg, ProjDefs: p.ProjDefs, Builder: p.Builder,
		DocText: docTextIn(result, p.ProjCfg, p.ProjDefs),
	})
}

type InvokeRawParams struct {
	Conn      transport.Connection
	Server    config.ServerConfig
	ConfigDir string
	Tool      string
	Params    map[string]any
}

func InvokeRaw(ctx context.Context, p InvokeRawParams) (json.RawMessage, error) {
	result, err := callTool(ctx, p)
	if err != nil {
		return nil, err
	}
	extracted, err := ExtractContent(result)
	return extracted, ExplainInputRequired(p.Server.Name, err)
}

func callTool(ctx context.Context, p InvokeRawParams) (json.RawMessage, error) {
	args, err := json.Marshal(transport.ToolCallParams{Name: p.Tool, Arguments: p.Params})
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	call := ToolCall{Server: p.Server, ConfigDir: p.ConfigDir, Tool: p.Tool}
	return WithinToolTimeout(ctx, call, func(ctx context.Context) (json.RawMessage, error) {
		return p.Conn.Call(ctx, "tools/call", args)
	})
}

type BuildEnvelopeParams struct {
	Raw      json.RawMessage
	ProjCfg  *config.ProjectionConfig
	ProjDefs *projection.Defaults
	Builder  *response.Builder
	DocText  *projection.DocText
}

func BuildEnvelope(p BuildEnvelopeParams) (*response.Envelope, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(p.Raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("parse upstream response: %w", err)
	}
	result := projection.Apply(projection.Params{
		Value: value, Config: p.ProjCfg, Defaults: p.ProjDefs, DocText: p.DocText,
	})
	return p.Builder.Build(response.BuildParams{
		Raw:       p.Raw,
		Summary:   result.Summary,
		Excluded:  result.ExcludedKeys,
		Truncated: result.Truncated,
	})
}

// ErrToolReturnedError marks a result with isError set, so callers can tell an upstream tool failure from a malformed result.
var ErrToolReturnedError = errors.New("tool returned error")

var ErrInputRequired = errors.New("upstream asked for user input")

type inputRequiredError struct{ server string }

func (e inputRequiredError) Error() string {
	return e.server + " asked for user input, which mini can only pass to an agent using MCP 2026-07-28 in proxy mode"
}

func (inputRequiredError) Unwrap() error { return ErrInputRequired }

// ExplainInputRequired names the server in an input_required error for callers that can't pass the
// request on to the agent; other errors are returned unchanged.
func ExplainInputRequired(server string, err error) error {
	if errors.Is(err, ErrInputRequired) {
		return inputRequiredError{server: server}
	}
	return err
}

// CheckResult reports decoding failures and upstream tool errors.
func CheckResult(raw json.RawMessage) error {
	if err := checkResultType(raw); err != nil {
		return err
	}
	result, err := parseToolResult(raw)
	if err != nil {
		return err
	}
	return checkToolResult(result)
}

func checkResultType(raw json.RawMessage) error {
	resultType, err := transport.ResultTypeOf(raw)
	if err != nil {
		return err
	}
	if resultType == transport.ResultInputRequired {
		return ErrInputRequired
	}
	return nil
}

func parseToolResult(raw json.RawMessage) (transport.ToolCallResult, error) {
	var result transport.ToolCallResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, fmt.Errorf("upstream returned non-standard response: %w", err)
	}
	return result, nil
}

func checkToolResult(result transport.ToolCallResult) error {
	if result.IsError {
		return fmt.Errorf("%w: %s", ErrToolReturnedError, joinText(result.Content))
	}
	return nil
}

func ExtractContent(raw json.RawMessage) (json.RawMessage, error) {
	result, err := checkedResult(raw)
	if err != nil {
		return nil, err
	}
	switch extractedFormOf(result) {
	case fromStructured:
		return result.StructuredContent, nil
	case fromSoleText:
		return extractSingleText(result.Content[0].Text)
	case fromNoContent:
		return json.RawMessage("[]"), nil
	case fromContentArray:
	}
	return rawContentArray(raw)
}

func checkedResult(raw json.RawMessage) (transport.ToolCallResult, error) {
	if err := checkResultType(raw); err != nil {
		return transport.ToolCallResult{}, err
	}
	result, err := parseToolResult(raw)
	if err != nil {
		return result, err
	}
	return result, checkToolResult(result)
}

type extractedForm int

const (
	fromStructured extractedForm = iota
	fromSoleText
	fromNoContent
	fromContentArray
)

func extractedFormOf(result transport.ToolCallResult) extractedForm {
	// structuredContent is the canonical form; text in content is a backward-compat duplicate.
	// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/357adac4b75939ef8ea37d3c40681be0b1db7d26/schema/2025-11-25/schema.ts#L1115
	switch {
	case len(result.StructuredContent) > 0:
		return fromStructured
	case len(result.Content) == 1 && len(textBlocks(result.Content)) == 1:
		return fromSoleText
	case len(result.Content) == 0:
		return fromNoContent
	default:
		return fromContentArray
	}
}

func extractSingleText(text string) (json.RawMessage, error) {
	text = strings.TrimSpace(text)
	if json.Valid([]byte(text)) {
		return json.RawMessage(text), nil
	}
	b, err := json.Marshal(text)
	return b, err
}

func rawContentArray(raw json.RawMessage) (json.RawMessage, error) {
	var envelope struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, err
	}
	return envelope.Content, nil
}

func textBlocks(items []transport.ContentItem) []string {
	var texts []string
	for _, item := range items {
		if item.Type == "text" && item.Text != "" {
			texts = append(texts, item.Text)
		}
	}
	return texts
}

func joinText(items []transport.ContentItem) string {
	return strings.Join(textBlocks(items), "\n")
}
