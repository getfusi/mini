package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// projectionFields has ProjectionConfig's fields without its decode methods, so they can decode it.
type projectionFields ProjectionConfig

var projectionOptions = projectionOptionNames()

func projectionOptionNames() []string {
	t := reflect.TypeFor[projectionFields]()
	names := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// UnmarshalYAML rejects unknown options, so a typo such as "exlude" fails instead of silently doing nothing.
func (p *ProjectionConfig) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		var options map[string]yaml.Node
		if err := node.Decode(&options); err != nil {
			return err
		}
		if key, found := unknownProjectionOption(slices.Collect(maps.Keys(options))); found {
			// Give the line, not the key, because YAML reads a token as a key in {exclude:abc}.
			return unknownOptionError(fmt.Sprintf("on line %d", options[key].Line))
		}
	}
	return node.Decode((*projectionFields)(p))
}

// UnmarshalJSON rejects unknown options, as UnmarshalYAML does.
func (p *ProjectionConfig) UnmarshalJSON(data []byte) error {
	var options map[string]json.RawMessage
	if err := json.Unmarshal(data, &options); err != nil {
		return err
	}
	if key, found := unknownProjectionOption(slices.Collect(maps.Keys(options))); found {
		return unknownOptionError(strconv.Quote(key))
	}
	return json.Unmarshal(data, (*projectionFields)(p))
}

func unknownProjectionOption(keys []string) (string, bool) {
	slices.Sort(keys)
	i := slices.IndexFunc(keys, func(key string) bool { return !slices.Contains(projectionOptions, key) })
	if i < 0 {
		return "", false
	}
	return keys[i], true
}

func unknownOptionError(which string) error {
	return fmt.Errorf("unknown projection option %s; options are %s", which, strings.Join(projectionOptions, ", "))
}
