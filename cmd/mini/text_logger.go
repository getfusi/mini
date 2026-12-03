package main

import (
	"io"
	"log/slog"

	"github.com/getfusi/mini/internal/transport"
)

// textLogger is the only way mini builds a log handler, so every line it writes has its URLs redacted.
func textLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: transport.RedactLogAttr}))
}
