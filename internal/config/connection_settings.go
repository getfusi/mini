package config

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
)

func connectionSettings(sc ServerConfig) ServerConfig {
	// Cleared by name so that a new setting counts by default: a needless reconnect costs seconds, but a missed edit
	// leaves the old settings running.
	sc.Projections, sc.ProjectionsErr, sc.UnsetEnv, sc.Enabled, sc.Permissions = nil, nil, nil, nil, nil
	return sc
}

func SameConnectionSettings(a, b ServerConfig) bool {
	return reflect.DeepEqual(connectionSettings(a), connectionSettings(b))
}

func (sc ServerConfig) ConnectionHash(blockPrivate bool) (string, error) {
	raw, err := json.Marshal(struct {
		Settings                 ServerConfig
		AgentAdded, BlockPrivate bool
	}{connectionSettings(sc), sc.AgentAdded, blockPrivate})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%t", sha256.Sum256(raw), blockPrivate), nil
}
