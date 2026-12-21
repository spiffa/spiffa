package store

import (
	"errors"
	"strings"
	"testing"
)

// Agents are principals of their own, made with their first token, and
// named as the agents table names them.
func TestEnsureAgent(t *testing.T) {
	s := openTest(t)
	for _, id := range []string{"claude-code", "gemini-cli", "gemini-cli", "bot-1", "my-agent-2"} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.EnsureAgent(id) }); err != nil {
			t.Fatalf("EnsureAgent(%s): %v", id, err)
		}
	}
	for id, want := range map[string]Principal{
		"gemini-cli": {ID: "gemini-cli", Kind: "agent", Name: "Gemini CLI"},
		"bot-1":      {ID: "bot-1", Kind: "agent", Name: "bot-1"},
		// the seeded rows keep their names
		"claude-code": {ID: "claude-code", Kind: "agent", Name: "Claude Code"},
	} {
		if p, err := s.Principal(t.Context(), id); err != nil || p != want {
			t.Errorf("Principal(%s) = %+v, %v, want %+v", id, p, err, want)
		}
	}
	for _, id := range []string{"owner", "", "Gemini", "-x", "a/b", "../x", ".x", "x y", strings.Repeat("a", 41)} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.EnsureAgent(id) }); !errors.Is(err, ErrInvalid) {
			t.Errorf("EnsureAgent(%q): %v, want ErrInvalid", id, err)
		}
	}
}
