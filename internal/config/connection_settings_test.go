package config

import (
	"errors"
	"reflect"
	"testing"
)

func TestConnectionHash_matchesReloadFieldSelection(t *testing.T) {
	base := ServerConfig{}
	a, _ := base.ConnectionHash(false)
	for _, field := range reflect.VisibleFields(reflect.TypeFor[ServerConfig]()) {
		t.Run(field.Name, func(t *testing.T) {
			changed := base
			v := reflect.ValueOf(&changed).Elem().FieldByIndex(field.Index)
			changeConnectionField(t, v)
			b, err := changed.ConnectionHash(false)
			if err != nil {
				t.Fatal(err)
			}
			if (a == b) != SameConnectionSettings(base, changed) {
				t.Fatal("digest and reload disagree for", field.Name)
			}
		})
	}
	b, _ := base.ConnectionHash(true)
	if a == b {
		t.Fatal("effective private-address policy omitted")
	}
}

func TestSameConnectionSettings(t *testing.T) {
	disabled := false
	base := ServerConfig{Name: "svc", URL: "https://mcp.example.com"}
	same := map[string]func(*ServerConfig){
		"projections": func(sc *ServerConfig) {
			sc.Projections = map[string]*ProjectionConfig{"*": {IncludeOnly: []string{"a"}}}
		},
		"broken projections": func(sc *ServerConfig) { sc.ProjectionsErr = &SourceError{} },
		"unset env":          func(sc *ServerConfig) { sc.UnsetEnv = errors.New("unset") },
		"enabled":            func(sc *ServerConfig) { sc.Enabled = &disabled },
	}
	for name, edit := range same {
		edited := base
		edit(&edited)
		if !SameConnectionSettings(base, edited) {
			t.Errorf("%s: want no reconnect for a change that applies without one", name)
		}
	}
	trusted := base
	trusted.AgentAdded = true
	if SameConnectionSettings(base, trusted) {
		t.Error("agent_added: want a reconnect, so trusting a server starts it")
	}
}

func changeConnectionField(t *testing.T, v reflect.Value) {
	t.Helper()
	switch {
	case v.Kind() == reflect.String:
		v.SetString("changed")
	case v.Kind() == reflect.Bool:
		v.SetBool(true)
	case v.Kind() == reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
	case v.Kind() == reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
	case v.Kind() == reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
	case v.Kind() == reflect.Interface:
		return
	default:
		t.Fatalf("add a value for %s", v.Type())
	}
}
