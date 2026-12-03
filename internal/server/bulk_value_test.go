//go:build test

package server_test

import (
	"strconv"
	"strings"
)

// bulk is long enough that cutting it outweighs mini's notice: mini leaves a result alone when trimming wouldn't
// shrink it.
var bulk = strings.Repeat("v", 600)

var longList = func() string {
	items := make([]string, 400)
	for i := range items {
		items[i] = strconv.Itoa(i + 1)
	}
	return "[" + strings.Join(items, ",") + "]"
}()
