package projection

import (
	"slices"

	"github.com/getfusi/mini/internal/config"
)

// Defaults are the global fallback limits when no projection config exists.
type Defaults struct {
	TextLimit          int
	DocTextLimit       int
	ContentFields      []string // field names auto-stripped when >= AutoStripThreshold chars
	AutoStripThreshold int      // 0 = disabled
}

func DefaultsFrom(cfg *config.Config) *Defaults {
	return &Defaults{
		TextLimit:          cfg.DefaultTextLimit,
		DocTextLimit:       cfg.DocTextLimit,
		ContentFields:      cfg.ContentFields,
		AutoStripThreshold: cfg.AutoStripThreshold,
	}
}

// effectiveConfig is the merged, runtime-ready config derived from ProjectionConfig + Defaults.
type effectiveConfig struct {
	includeOnly        []string
	exclude            [][]config.ExcludeStep
	listLimits         map[string]int
	textLimits         map[string]int
	defaultListLimit   int
	defaultTextLimit   int
	docTextLimit       int
	stripContent       bool
	contentFieldSet    map[string]bool // precomputed set for O(1) lookup
	autoStripThreshold int
	docText            *DocText
}

func (c *effectiveConfig) textLimitFor(field string, path []string) int {
	if v, ok := c.textLimits[field]; ok {
		return v
	}
	if c.docText != nil && c.docTextOn() && slices.Equal(c.docText.Path, path) {
		return c.docTextLimit
	}
	return c.defaultTextLimit
}

func (c *effectiveConfig) listLimitFor(field string) int {
	if field != "" {
		if v, ok := c.listLimits[field]; ok {
			return v
		}
	}
	return c.defaultListLimit
}

func mergeWithDefaults(cfg *config.ProjectionConfig, d *Defaults) *effectiveConfig {
	e := effectiveFromDefaults(d)
	if cfg == nil {
		return e
	}
	applyProjectionConfig(e, cfg)
	return e
}

func effectiveFromDefaults(d *Defaults) *effectiveConfig {
	e := &effectiveConfig{
		defaultTextLimit:   d.TextLimit,
		docTextLimit:       d.DocTextLimit,
		autoStripThreshold: d.AutoStripThreshold,
	}
	if len(d.ContentFields) > 0 {
		e.contentFieldSet = make(map[string]bool, len(d.ContentFields))
		for _, f := range d.ContentFields {
			e.contentFieldSet[f] = true
		}
	}
	return e
}

func applyProjectionConfig(e *effectiveConfig, cfg *config.ProjectionConfig) {
	e.includeOnly = cfg.IncludeOnly
	e.exclude = prepareExclusions(cfg.Exclude)
	e.listLimits = cfg.ListLimits
	if v, ok := cfg.ListLimits["default"]; ok {
		e.defaultListLimit = v
	}
	e.textLimits = cfg.TextLimits
	if cfg.StripMarkup {
		e.stripContent = true
	}
}

func prepareExclusions(rules []string) [][]config.ExcludeStep {
	var paths [][]config.ExcludeStep
	for _, rule := range rules {
		if steps, err := config.ParseExcludePath(rule); err == nil {
			paths = append(paths, steps)
		}
	}
	return paths
}
