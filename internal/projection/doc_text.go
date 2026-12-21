package projection

import "github.com/getfusi/mini/internal/config"

// DocText is a value's one long text, which gets the doc text limit in place of the default string limit.
type DocText struct {
	Path []string
}

// Params is what Apply projects: Value under Config, with Defaults for whatever Config leaves unset.
type Params struct {
	Value    any
	Config   *config.ProjectionConfig
	Defaults *Defaults
	DocText  *DocText
}

func (c *effectiveConfig) docTextOn() bool {
	return c.defaultStringLimit > 0 && c.docTextLimit > c.defaultStringLimit
}

// noteLongString records a string longer than the default string limit, even one with its own string_limits
// entry, so adding a rule for one field never changes which other field gets the doc text limit.
func (c projCtx) noteLongString(runes int) {
	if c.inList || !c.cfg.docTextOn() || runes <= c.cfg.defaultStringLimit || len(*c.longStrings) > 1 {
		return
	}
	*c.longStrings = append(*c.longStrings, c.path)
}
