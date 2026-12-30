package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const testFooterFormat = `
{model} · {effort} · ctx {ctx}
{elapsed} · in {in} · out {out} · cache {cache}
5h {5h} ({5h_reset}) · week {week} ({week_reset})
{dir} · {branch}
`

type highlightingPlatform struct{ stubPlatformEngine }

func (p *highlightingPlatform) HighlightReplyFooter(text string) string { return "<" + text + ">" }

func writeTestGitHead(t *testing.T, gitDir, head string) {
	t.Helper()
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(head+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReplyFooterFormat_FullLayoutAndHighlight(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "my-app")
	writeTestGitHead(t, filepath.Join(workDir, ".git"), "ref: refs/heads/feature/footer")
	fiveHour := time.Date(2027, 1, 4, 3, 0, 0, 0, time.Local)
	week := time.Date(2027, 1, 5, 10, 0, 0, 0, time.Local) // a Tuesday

	session := newControllableSession("s")
	session.model, session.reasoningEffort = "gpt-5.4", "medium"
	session.contextUsage = &ContextUsage{UsedTokens: 146_800, ContextWindow: 1_000_000}
	session.report = &UsageReport{Buckets: []UsageBucket{{Windows: []UsageWindow{
		{UsedPercent: 91, WindowSeconds: 18000, ResetAtUnix: fiveHour.Unix(), Warning: true},
		{UsedPercent: 32, WindowSeconds: 604800, ResetAtUnix: week.Unix()},
	}}}}
	turn := newReplyFooterTurn(time.Now().Add(-138*time.Second), Event{
		InputTokens: 10, CacheCreationInputTokens: 91_994, CacheReadInputTokens: 203_703, OutputTokens: 11_462,
	})

	for _, tc := range []struct {
		lang Language
		p    Platform
		want string
	}{
		{LangChinese, &highlightingPlatform{}, "gpt-5.4 · medium · ctx 15%\n2m18s · in 296k · out 11.5k · cache 69%\n<5h 91% (03:00)> · week 32% (周二 10:00)\nmy-app · feature/footer"},
		{LangEnglish, &stubPlatformEngine{n: "plain"}, "gpt-5.4 · medium · ctx 15%\n2m18s · in 296k · out 11.5k · cache 69%\n5h 91% (03:00) · week 32% (Tue 10:00)\nmy-app · feature/footer"},
	} {
		e := NewEngine("test", &stubAgent{}, []Platform{tc.p}, "", tc.lang)
		e.SetReplyFooterEnabled(true)
		e.SetReplyFooterFormat(testFooterFormat)
		got := e.renderReplyFooterFormat(e.customReplyFooterFormat(), tc.p, e.agent, session, workDir, turn)
		if got != tc.want {
			t.Errorf("%s footer =\n%s\nwant\n%s", tc.lang, got, tc.want)
		}
	}
}

func TestReplyFooterFormat_DropsUnavailableSegments(t *testing.T) {
	e := NewEngine("test", &stubAgent{}, nil, "", LangEnglish)
	e.SetReplyFooterEnabled(true)
	e.SetReplyFooterFormat(testFooterFormat + "note {typo}")
	workDir := filepath.Join(t.TempDir(), "plain")
	session := newControllableSession("s")
	session.model = "gpt-5.4"
	got := e.renderReplyFooterFormat(e.customReplyFooterFormat(), nil, e.agent, session, workDir, replyFooterTurn{})
	if want := "gpt-5.4\nplain\nnote {typo}"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}

	e.SetReplyFooterEnabled(false)
	if got := e.customReplyFooterFormat(); got != "" {
		t.Errorf("format with the footer disabled = %q, want empty", got)
	}
}

func TestProcessInteractiveEvents_UsesReplyFooterFormat(t *testing.T) {
	p := &stubPlatformEngine{n: "telegram"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetReplyFooterEnabled(true)
	e.SetReplyFooterFormat("{model} · out {out} · 5h {5h}")

	sessionKey := "telegram:user-format"
	session := e.sessions.GetOrCreateActive(sessionKey)
	agentSession := newControllableSession("s-format")
	agentSession.model = "gpt-5.4"
	agentSession.report = &UsageReport{Buckets: []UsageBucket{{Windows: []UsageWindow{{UsedPercent: 17, WindowSeconds: 18000}}}}}
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx"}
	e.interactiveStates[sessionKey] = state

	agentSession.events <- Event{Type: EventResult, Content: "answer", OutputTokens: 2900, Done: true}
	e.processInteractiveEvents(state, session, e.sessions, sessionKey, "m", time.Now(), nil, nil, state.replyCtx, 0)

	sent := p.getSent()
	if want := "answer\n\n*gpt-5.4 · out 2.9k · 5h 17%*"; len(sent) != 1 || sent[0] != want {
		t.Fatalf("sent = %q, want %q", sent, want)
	}
}

func TestReplyFooterNumbers(t *testing.T) {
	for n, want := range map[int]string{999: "999", 2900: "2.9k", 99_900: "99.9k", 99_960: "100k", 295_707: "296k", 999_600: "1.0M", 12_300_000: "12.3M"} {
		if got := formatReplyFooterTokens(n); got != want {
			t.Errorf("tokens %d = %q, want %q", n, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		900 * time.Millisecond: "0s", 59 * time.Second: "59s", 62 * time.Second: "1m02s", 72 * time.Minute: "1h12m",
	} {
		if got := formatReplyFooterElapsed(d); got != want {
			t.Errorf("elapsed %s = %q, want %q", d, got, want)
		}
	}
}

func TestGitBranch(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	writeTestGitHead(t, filepath.Join(repo, ".git"), "ref: refs/heads/main")
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(root, "wt")
	writeTestGitHead(t, filepath.Join(repo, ".git", "worktrees", "wt"), "0123456789abcdef")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: ../repo/.git/worktrees/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for dir, want := range map[string]string{repo: "main", sub: "main", link: "main", worktree: "0123456", root: ""} {
		if got := gitBranch(dir); got != want {
			t.Errorf("gitBranch(%s) = %q, want %q", dir, got, want)
		}
	}
}
