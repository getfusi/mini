//go:build test

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/getfusi/mini/internal/transport"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
)

func benchSrv(b *testing.B) *server.Server {
	b.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = b.TempDir()
	return server.New(
		server.Params{Config: cfg, ConfigDir: b.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
	)
}

func buildBenchInput(call []byte) []byte {
	p, _ := json.Marshal(map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "bench", "version": "0"},
	})
	init, _ := json.Marshal(map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": 0, "method": "initialize",
		"params": json.RawMessage(p),
	})
	return append(append(init, '\n'), call...)
}

func BenchmarkExec_inline(b *testing.B) {
	srv := benchSrv(b)
	fake := fakeConnWithResponse("toolA", `{"content":[{"type":"text","text":"ok"}]}`)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	input := buildBenchInput(callTool("svc__toolA", map[string]any{}))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv.Serve(ctx, bytes.NewReader(input), io.Discard) //nolint:errcheck
	}
}

func BenchmarkExec_concurrent(b *testing.B) {
	srv := benchSrv(b)
	fake := fakeConnWithResponse("toolA", `{"content":[{"type":"text","text":"ok"}]}`)
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	input := buildBenchInput(callTool("svc__toolA", map[string]any{}))

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			srv.Serve(ctx, bytes.NewReader(input), io.Discard) //nolint:errcheck
		}
	})
}
