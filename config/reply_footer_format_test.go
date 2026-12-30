package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_ReplyFooterFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `
[[projects]]
name = "demo"
reply_footer_format = """
{model} · ctx {ctx}
{dir}
"""

[projects.agent]
type = "codex"

[[projects.platforms]]
type = "telegram"

[projects.platforms.options]
token = "x"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{model} · ctx {ctx}\n{dir}\n"; cfg.Projects[0].ReplyFooterFormat != want {
		t.Fatalf("ReplyFooterFormat = %q, want %q", cfg.Projects[0].ReplyFooterFormat, want)
	}
}
