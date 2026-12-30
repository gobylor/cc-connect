package claudecode

import (
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

var _ core.ModelDisplayNamer = (*Agent)(nil)

func TestModelDisplayName(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-5-6":           "Opus 5.6",
		"claude-opus-4-7[1m]":       "Opus 4.7",
		"claude-fable-5":            "Fable 5",
		"claude-haiku-4-5-20251001": "Haiku 4.5",
		"claude-sonnet-4-20250514":  "Sonnet 4",
		"opus[1m]":                  "opus[1m]",
		"MiniMax-M3":                "MiniMax-M3",
		"":                          "",
	} {
		if got := (&Agent{}).ModelDisplayName(id); got != want {
			t.Errorf("ModelDisplayName(%q) = %q, want %q", id, got, want)
		}
	}
}
