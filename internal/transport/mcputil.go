package transport

import "uuid"

// NewSessionID generates a random UUID v4 for session identification.
func NewSessionID() string {
	return uuid.NewV4().String()
}

func normalizeID(id any) any {
	// encoding/json decodes a number in an any as float64, but calls are registered under int64 IDs.
	if f, ok := id.(float64); ok {
		return int64(f)
	}
	return id
}
