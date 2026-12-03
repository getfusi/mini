package main

import (
	"fmt"
	"strings"

	"github.com/getfusi/mini/internal/termtext"
	"github.com/getfusi/mini/internal/transport"

	"github.com/getfusi/mini/internal/config"
)

const unknownTransport = "-"

func singleLine(err error) string {
	return termtext.Line(strings.Join(strings.Fields(transport.RedactedError(err).Error()), " "))
}

func projectionsError(sc config.ServerConfig) error {
	return fmt.Errorf("projections: %w", sc.ProjectionsErr.Err)
}
