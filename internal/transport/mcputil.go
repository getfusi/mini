package transport

import (
	"math"
	"uuid"
)

// NewSessionID generates a random UUID v4 for session identification.
func NewSessionID() string {
	return uuid.NewV4().String()
}

func callID(id any) (int64, bool) {
	number, ok := id.(float64)
	return int64(number), ok && number == math.Trunc(number)
}
