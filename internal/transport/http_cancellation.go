package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/getfusi/mini/internal/clock"
)

func (c *HTTPConnection) cancelAbandonedRequest(req *http.Request, call httpCall, err error) {
	if abandonedByCaller(req.Context(), call, err) {
		go c.sendCancellation(context.WithoutCancel(req.Context()), req, call.ID)
	}
}

// abandonedByCaller says whether an attempt failed because its caller gave up, so the upstream may
// still be running it. Only the legacy era sends a notice; modern-era HTTP cancellation isn't handled yet.
func abandonedByCaller(ctx context.Context, call httpCall, err error) bool {
	ctxErr := ctx.Err()
	return call.modernVersion == "" && cancellable(call.Method) && ctxErr != nil && errors.Is(err, ctxErr)
}

func (c *HTTPConnection) sendCancellation(parent context.Context, original *http.Request, id any) {
	ctx, cancel := clock.WithTimeout(parent, c.clock, upstreamCancelTimeout)
	defer cancel()
	if err := c.postCancellation(ctx, original, id); err != nil {
		slog.Debug("send upstream cancellation", "err", RedactedError(err))
	}
}

func (c *HTTPConnection) postCancellation(ctx context.Context, original *http.Request, id any) error {
	req, err := buildCancellationRequest(ctx, original, id)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // Best-effort notification; no response data is consumed.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("cancellation: HTTP status %d", resp.StatusCode)
	}
	return nil
}

func buildCancellationRequest(ctx context.Context, original *http.Request, id any) (*http.Request, error) {
	rawID, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	params, err := json.Marshal(CancelledParams{RequestID: rawID})
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(Notification{JsonRPC: JsonRPCVersion, Method: NotificationCancelled, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, original.URL.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header = original.Header.Clone()
	return req, nil
}
