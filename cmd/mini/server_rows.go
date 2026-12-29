package main

import (
	"fmt"

	"github.com/getfusi/mini/internal/config"
)

const unknownTransport = "-"

func projectionsError(sc config.ServerConfig) error {
	return fmt.Errorf("projections: %w", sc.ProjectionsErr.Err)
}
