package shellenv

import (
	"maps"
	"testing"
)

const testMarker = "mini-env-0123"

func TestParseEnv_ReadsOnlyBetweenMarkers(t *testing.T) {
	out := "Last login: today\nwelcome!\x00NOISE=1\n" + testMarker +
		"A=1\x00MULTI=line one\nline two\x00EQ=a=b==c\x00EMPTY=\x00" + testMarker + "logout noise\x00AFTER=1"
	env, ok := parseEnv([]byte(out), testMarker)
	want := map[string]string{"A": "1", "MULTI": "line one\nline two", "EQ": "a=b==c", "EMPTY": ""}
	if !ok || !maps.Equal(env, want) {
		t.Fatalf("parseEnv = %q, %v; want %q, true", env, ok, want)
	}
}

func TestParseEnv_MissingMarker_NotOK(t *testing.T) {
	for name, out := range map[string]string{
		"no marker":         "A=1\x00B=2\x00",
		"no closing marker": testMarker + "A=1\x00B=2\x00",
	} {
		t.Run(name, func(t *testing.T) {
			if env, ok := parseEnv([]byte(out), testMarker); ok {
				t.Fatalf("parseEnv = %q, true; want not ok, since the output may be cut short", env)
			}
		})
	}
}

func TestPick_KeepsOnlyNamesAsked(t *testing.T) {
	got := pick(map[string]string{"WANTED": "x", "OTHER": "y"}, []string{"WANTED", "ABSENT"})
	if want := map[string]string{"WANTED": "x"}; !maps.Equal(got, want) {
		t.Fatalf("pick = %q, want %q", got, want)
	}
}
