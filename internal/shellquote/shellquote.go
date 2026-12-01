// Package shellquote quotes words for the commands mini prints for people to paste into a shell.
package shellquote

import (
	"regexp"
	"strings"
)

var safe = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+-]+$`)

// Word leaves a word the shell reads as itself bare and single-quotes any other.
func Word(s string) string {
	if safe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
