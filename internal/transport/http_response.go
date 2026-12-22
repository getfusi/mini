package transport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type HTTPStatusError struct {
	Method          string
	StatusCode      int
	Body            string
	RPC             *RPCError
	WWWAuthenticate string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("http %s: status %d: %s", e.Method, e.StatusCode, e.Body)
}

// Compares the whole message, because a tool that has already run can mention a session in its own 400.
func (e *HTTPStatusError) saysSessionUnknown() bool {
	message := e.Body
	if e.RPC != nil {
		message = e.RPC.Message
	}
	switch strings.TrimPrefix(strings.ToLower(strings.TrimSpace(message)), "bad request: ") {
	case "no valid session id provided", "no valid session id", "invalid or missing session id",
		"invalid session id", "session not found", "server not initialized":
		return true
	}
	return false
}

func (c *HTTPConnection) parsePostBody(body []byte, requestID any) (json.RawMessage, error) {
	messages, err := splitHTTPMessages(body)
	if err != nil {
		return nil, err
	}
	return c.findPostResponse(messages, requestID)
}

func (c *HTTPConnection) findPostResponse(messages []json.RawMessage, requestID any) (json.RawMessage, error) {
	var responses unmatchedPostResponses
	for _, message := range messages {
		parsed, err := c.parseHTTPMessage(message, requestID)
		if err != nil {
			return nil, err
		}
		if !parsed.response {
			continue
		}
		responses.add(parsed)
		if parsed.matched && parsed.rpcError != nil {
			return nil, parsed.rpcError
		}
		if parsed.matched {
			return parsed.result, nil
		}
	}
	return nil, responses.notFoundError(requestID)
}

type unmatchedPostResponses struct {
	count     int
	soleError *RPCError
}

func (r *unmatchedPostResponses) add(message parsedHTTPMessage) {
	r.count++
	r.soleError = message.rpcError
}

func (r unmatchedPostResponses) notFoundError(requestID any) error {
	if r.count == 1 && r.soleError != nil {
		return r.soleError
	}
	return unusableResponseError{fmt.Errorf("response for request id %v not found", requestID)}
}

// unusableResponseError marks a reply body that answers nothing.
type unusableResponseError struct{ err error }

func (e unusableResponseError) Error() string { return e.err.Error() }

func (e unusableResponseError) Unwrap() error { return e.err }

type parsedHTTPMessage struct {
	result   json.RawMessage
	rpcError *RPCError
	response bool
	matched  bool
}

func (c *HTTPConnection) parseHTTPMessage(message []byte, requestID any) (parsedHTTPMessage, error) {
	var rpc struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err := json.Unmarshal(message, &rpc); err != nil {
		err = fmt.Errorf("parse response: %w: %s", err, message[:min(200, len(message))])
		return parsedHTTPMessage{}, unusableResponseError{err}
	}
	if len(rpc.ID) == 0 && rpc.Method != "" {
		c.handleNotification(Notification{JsonRPC: JsonRPCVersion, Method: rpc.Method, Params: rpc.Params})
		return parsedHTTPMessage{}, nil
	}
	return parsedHTTPMessage{
		result: rpc.Result, rpcError: rpc.Error,
		response: true, matched: sameJSONID(rpc.ID, requestID),
	}, nil
}

func sameJSONID(raw json.RawMessage, id any) bool {
	want, err := json.Marshal(id)
	return err == nil && bytes.Equal(bytes.TrimSpace(raw), want)
}

func nonRetryableHTTPError(resp *http.Response, method string, errBody []byte) error {
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("http %s: status %d: %w", method, resp.StatusCode,
			&UnauthorizedError{WWWAuthenticate: wwwAuthenticate(resp.Header)})
	}
	return newHTTPStatusError(resp, method, errBody)
}

func newHTTPStatusError(resp *http.Response, method string, errBody []byte) *HTTPStatusError {
	return &HTTPStatusError{
		Method: method, StatusCode: resp.StatusCode, Body: string(errBody), RPC: parseHTTPStatusRPC(errBody),
		WWWAuthenticate: wwwAuthenticate(resp.Header),
	}
}

// Servers that reject an unknown session with 400 send no request id; an answer about the request itself carries it.
func answersRequest(errBody []byte, id any) bool {
	response, ok := decodeHTTPStatusRPC(errBody)
	return ok && sameJSONID(response.ID, id)
}

func parseHTTPStatusRPC(body []byte) *RPCError {
	response, ok := decodeHTTPStatusRPC(body)
	if !ok {
		return nil
	}
	return response.Error
}

type httpStatusRPCResponse struct {
	JsonRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *RPCError       `json:"error"`
}

func decodeHTTPStatusRPC(body []byte) (httpStatusRPCResponse, bool) {
	var response httpStatusRPCResponse
	err := json.Unmarshal(body, &response)
	valid := err == nil && response.JsonRPC == JsonRPCVersion && len(response.ID) > 0 && response.Error != nil
	return response, valid
}

func wwwAuthenticate(header http.Header) string {
	return strings.Join(header.Values("WWW-Authenticate"), ", ")
}
