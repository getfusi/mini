package projection

// DocText is a value's one long text, which gets the doc text limit in place of the default text limit.
type DocText struct {
	Path []string
}

func (c *effectiveConfig) docTextOn() bool {
	return c.defaultTextLimit > 0 && c.docTextLimit > c.defaultTextLimit
}

func (c projCtx) noteLongString(runes int) {
	if c.inList || !c.cfg.docTextOn() || runes <= c.cfg.defaultTextLimit || len(*c.longStrings) > 1 {
		return
	}
	*c.longStrings = append(*c.longStrings, c.path)
}
