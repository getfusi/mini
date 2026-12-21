package projection

// DocText is a value's one long text, which gets the doc text limit in place of the default string limit.
type DocText struct {
	Path []string
}

func (c *effectiveConfig) docTextOn() bool {
	return c.defaultStringLimit > 0 && c.docTextLimit > c.defaultStringLimit
}

func (c projCtx) noteLongString(runes int) {
	if c.inList || !c.cfg.docTextOn() || runes <= c.cfg.defaultStringLimit || len(*c.longStrings) > 1 {
		return
	}
	*c.longStrings = append(*c.longStrings, c.path)
}
