package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBusyMessageMode(t *testing.T) {
	load := func(mode string) (*Config, error) {
		path := filepath.Join(t.TempDir(), "config.toml")
		body := "[[projects]]\nname = \"p\"\nbusy_message_mode = \"" + mode + "\"\n\n[projects.agent]\ntype = \"claudecode\"\n\n" +
			"[[projects.platforms]]\ntype = \"telegram\"\n\n[projects.platforms.options]\ntoken = \"x\"\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	for _, mode := range []string{"", "queue", "steer", " Steer "} {
		cfg, err := load(mode)
		if err != nil {
			t.Fatalf("%q: %v", mode, err)
		}
		if got := cfg.Projects[0].BusyMessageMode; got != mode {
			t.Fatalf("BusyMessageMode = %q, want %q", got, mode)
		}
	}
	if _, err := load("stear"); err == nil || !strings.Contains(err.Error(), "busy_message_mode") {
		t.Fatalf("a typo must be reported, got %v", err)
	}
}
