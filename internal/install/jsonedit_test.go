package install

import (
	"encoding/json"
	"strings"
	"testing"
)

// The editor changes hooks.SessionStart alone: every other member keeps its
// place and its text, strings unescaped as written, and the result is
// indented as Claude Code writes settings.json.
func TestEditSessionStartKeepsEverythingElse(t *testing.T) {
	settings := `{"z":1,"hooks":{"Stop":[{"hooks":[{"type":"command","command":"a && b <ok>"}]}],"SessionStart":[{"matcher":"startup"}]},"a":"ä"}`
	entry := json.RawMessage(`{"matcher":"resume"}`)
	got, err := editSessionStart([]byte(settings), func(entries []json.RawMessage) []json.RawMessage {
		return append(entries, entry)
	})
	want := `{
  "z": 1,
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "a && b <ok>"
          }
        ]
      }
    ],
    "SessionStart": [
      {
        "matcher": "startup"
      },
      {
        "matcher": "resume"
      }
    ]
  },
  "a": "ä"
}
`
	if err != nil || string(got) != want {
		t.Errorf("editSessionStart: %v\n%s\nwant\n%s", err, got, want)
	}
}

// A SessionStart left empty goes, and so does a hooks left empty; settings
// that are empty start as an empty object, and a new SessionStart and hooks
// go last.
func TestEditSessionStartAddsAndDropsEmptyMembers(t *testing.T) {
	entry := json.RawMessage(`{"matcher":"startup"}`)
	add := func(entries []json.RawMessage) []json.RawMessage { return append(entries, entry) }
	none := func([]json.RawMessage) []json.RawMessage { return nil }
	for _, c := range []struct {
		name, settings string
		edit           func([]json.RawMessage) []json.RawMessage
		want           string
	}{
		{"empty settings", "  \n", add, "{\n  \"hooks\": {\n    \"SessionStart\": [\n      {\n        \"matcher\": \"startup\"\n      }\n    ]\n  }\n}\n"},
		{"no hooks", `{"model":"opus"}`, add, "{\n  \"model\": \"opus\",\n  \"hooks\": {\n    \"SessionStart\": [\n      {\n        \"matcher\": \"startup\"\n      }\n    ]\n  }\n}\n"},
		{"the last entry", `{"hooks":{"SessionStart":[{"matcher":"startup"}]},"model":"opus"}`, none, "{\n  \"model\": \"opus\"\n}\n"},
		{"another hook stays", `{"hooks":{"SessionStart":[{}],"Stop":[]}}`, none, "{\n  \"hooks\": {\n    \"Stop\": []\n  }\n}\n"},
	} {
		got, err := editSessionStart([]byte(c.settings), c.edit)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.name, err, got, c.want)
		}
	}
}

// Settings that are not one JSON object, or whose hooks or SessionStart are
// of another type, are refused.
func TestEditSessionStartRefusesOtherJSON(t *testing.T) {
	keep := func(entries []json.RawMessage) []json.RawMessage { return entries }
	for settings, want := range map[string]string{
		`[]`:                            "not a JSON object",
		`{"a":1} {"b":2}`:               "more than one JSON value",
		`{"a":1`:                        "unexpected end of JSON input",
		`{"hooks":[]}`:                  "hooks: not a JSON object",
		`{"hooks":{"SessionStart":{}}}`: "hooks.SessionStart",
	} {
		if _, err := editSessionStart([]byte(settings), keep); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("editSessionStart(%s): %v, want an error with %q", settings, err, want)
		}
	}
}

// set changes a member in its place or adds it last; del drops it; get
// falls back to its default.
func TestMembersSetGetDel(t *testing.T) {
	ms, err := members([]byte(`{"a":1,"b":"x","c":[1, 2]}`))
	if err != nil {
		t.Fatal(err)
	}
	ms = set(ms, "b", []byte(`"y"`))
	ms = set(ms, "d", []byte(`{}`))
	ms = del(ms, "a")
	if got := string(object(ms)); got != `{"b":"y","c":[1, 2],"d":{}}` {
		t.Errorf("object: %s", got)
	}
	if got := string(get(ms, "a", "none")); got != "none" {
		t.Errorf("get of a dropped member: %s", got)
	}
	if got := string(array([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"<&>"`)})); got != `[1,"<&>"]` {
		t.Errorf("array: %s", got)
	}
}
