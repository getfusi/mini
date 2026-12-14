package transport

import (
	"bufio"
	"io"
)

func NewScanner(r io.Reader) *bufio.Scanner {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64*1024), MaxMessageBytes+len("\n"))
	return s
}
