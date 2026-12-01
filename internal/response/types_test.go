//go:build test

package response_test

import (
	"encoding/json"
	"testing"

	"github.com/getfusi/mini/internal/response"
)

func TestEnvelope_NullSuccessDataStillSerializesDataKey(t *testing.T) {
	env := &response.Envelope{}
	b, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(b); got != `{"data":null}` {
		t.Errorf("got %s, want data:null preserved for a successful null result", got)
	}
}

func TestEnvelope_ErrorNeverIncludesDataKey(t *testing.T) {
	env := response.BuildError(response.BuildErrorParams{Code: "tool_error", Message: "boom"})
	b, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["data"]; ok {
		t.Errorf("error envelope must not include a data key at all, got: %s", b)
	}
}

func TestEnvelope_ErrorCommand_IsItsOwnKeyOnlyWhenSet(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    string
	}{
		{command: "", want: `{"error":"not_found","message":"gone"}`},
		{command: "mini ls", want: `{"command":"mini ls","error":"not_found","message":"gone"}`},
	} {
		env := response.BuildError(response.BuildErrorParams{Code: "not_found", Message: "gone", Command: tc.command})
		b, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("error envelope with command %q = %s, want %s", tc.command, b, tc.want)
		}
	}
}
