package transport

import (
	"math"
	"uuid"
)

// NewSessionID generates a random UUID v4 for session identification.
func NewSessionID() string {
	return uuid.NewV4().String()
}

// callID reports false for an id mini can't have sent, since it numbers its calls with whole numbers.
func callID(id any) (int64, bool) {
	number, ok := id.(float64) // how encoding/json decodes any number
	return int64(number), ok && number == math.Trunc(number)
}
