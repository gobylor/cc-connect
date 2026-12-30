package core

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	replyFooterSeparator   = " · "
	replyFooterSessionSecs = 5 * 60 * 60
	replyFooterWeekSecs    = 7 * 24 * 60 * 60
)

var (
	replyFooterPlaceholderRe = regexp.MustCompile(`\{[a-z0-9_]+\}`)
	replyFooterPlaceholders  = []string{
		"{model}", "{effort}", "{ctx}", "{elapsed}", "{in}", "{out}", "{cache}",
		"{5h}", "{5h_reset}", "{week}", "{week_reset}", "{dir}", "{branch}",
	}
)

// ModelDisplayNamer is an optional interface for agents that can shorten a raw
// model id to the name people use for it. Unknown ids are returned unchanged.
type ModelDisplayNamer interface {
	ModelDisplayName(model string) string
}

// ReplyFooterHighlighter is an optional interface for platforms that can make
// part of a reply footer stand out, e.g. a quota window that is nearly used up.
type ReplyFooterHighlighter interface {
	HighlightReplyFooter(text string) string
}

// replyFooterTurn is the part of the footer data that belongs to one turn.
type replyFooterTurn struct {
	elapsed   time.Duration
	input     int // input tokens over the whole turn, cache tokens included
	cacheRead int
	output    int
}

func newReplyFooterTurn(start time.Time, event Event) replyFooterTurn {
	return replyFooterTurn{
		elapsed:   time.Since(start),
		input:     event.InputTokens + event.CacheCreationInputTokens + event.CacheReadInputTokens,
		cacheRead: event.CacheReadInputTokens,
		output:    event.OutputTokens,
	}
}

// SetReplyFooterFormat replaces the built-in reply footer layout. Empty keeps
// the built-in one. Subordinate to SetReplyFooterEnabled.
func (e *Engine) SetReplyFooterFormat(format string) {
	format = strings.TrimSpace(format)
	for _, name := range replyFooterPlaceholderRe.FindAllString(format, -1) {
		if !slices.Contains(replyFooterPlaceholders, name) {
			slog.Warn("reply_footer_format: unknown placeholder is shown as text", "placeholder", name)
		}
	}
	e.replyFooterFormat.Store(&format)
}

func (e *Engine) customReplyFooterFormat() string {
	if format := e.replyFooterFormat.Load(); format != nil && e.replyFooterEnabled {
		return *format
	}
	return ""
}

// renderReplyFooterFormat fills in the configured layout. A segment (text
// between " · ") is dropped when any value it names is unavailable, and a line
// with no segments left is dropped too, so missing data never shows as 0%.
func (e *Engine) renderReplyFooterFormat(format string, p Platform, agent Agent, session AgentSession, workspaceDir string, turn replyFooterTurn) string {
	values, warnings := e.replyFooterValues(format, agent, session, workspaceDir, turn)
	highlighter, _ := p.(ReplyFooterHighlighter)

	var lines []string
	for line := range strings.SplitSeq(format, "\n") {
		var segments []string
		for segment := range strings.SplitSeq(strings.TrimSpace(line), replyFooterSeparator) {
			missing, warn := false, false
			text := replyFooterPlaceholderRe.ReplaceAllStringFunc(segment, func(name string) string {
				if !slices.Contains(replyFooterPlaceholders, name) {
					return name
				}
				missing = missing || values[name] == ""
				warn = warn || warnings[name]
				return values[name]
			})
			if missing || strings.TrimSpace(text) == "" {
				continue
			}
			if warn && highlighter != nil {
				text = highlighter.HighlightReplyFooter(text)
			}
			segments = append(segments, text)
		}
		if len(segments) > 0 {
			lines = append(lines, strings.Join(segments, replyFooterSeparator))
		}
	}
	return strings.Join(lines, "\n")
}

func (e *Engine) replyFooterValues(format string, agent Agent, session AgentSession, workspaceDir string, turn replyFooterTurn) (values map[string]string, warnings map[string]bool) {
	values = map[string]string{
		"{model}":  replyFooterModel(session, agent),
		"{effort}": replyFooterReasoningEffort(session, agent),
	}
	warnings = map[string]bool{}
	if namer, ok := agent.(ModelDisplayNamer); ok {
		values["{model}"] = namer.ModelDisplayName(values["{model}"])
	}
	if usage := replyFooterSessionContextUsage(session); usage != nil && usage.ContextWindow > 0 && usage.UsedTokens > 0 {
		values["{ctx}"] = replyFooterPercent(usage.UsedTokens, usage.ContextWindow)
	}
	if turn.elapsed > 0 {
		values["{elapsed}"] = formatReplyFooterElapsed(turn.elapsed)
	}
	if turn.input > 0 {
		values["{in}"] = formatReplyFooterTokens(turn.input)
	}
	if turn.output > 0 {
		values["{out}"] = formatReplyFooterTokens(turn.output)
	}
	if turn.cacheRead > 0 {
		values["{cache}"] = replyFooterPercent(turn.cacheRead, turn.input)
	}
	if dir := replyFooterFullWorkDir(session, agent, workspaceDir); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		values["{dir}"] = filepath.Base(dir)
		if strings.Contains(format, "{branch}") {
			values["{branch}"] = gitBranch(dir)
		}
	}
	if strings.Contains(format, "{5h") || strings.Contains(format, "{week") {
		for _, w := range e.replyFooterQuotaWindows(session) {
			var name string
			reset := time.Unix(w.ResetAtUnix, 0)
			resetText := reset.Format("15:04")
			switch w.WindowSeconds {
			case replyFooterSessionSecs:
				name = "5h"
			case replyFooterWeekSecs:
				name = "week"
				resetText = shortWeekday(e.i18n.currentLang(), reset.Weekday()) + " " + resetText
			default:
				continue
			}
			values["{"+name+"}"] = replyFooterPercent(w.UsedPercent, 100)
			warnings["{"+name+"}"] = w.Warning
			if w.ResetAtUnix > 0 {
				values["{"+name+"_reset}"] = resetText
			}
		}
	}
	return values, warnings
}

// replyFooterQuotaWindows returns the quota windows a running session reports.
// Agent-level probes are left out: they can take seconds.
func (e *Engine) replyFooterQuotaWindows(session AgentSession) []UsageWindow {
	reporter, ok := session.(UsageReporter)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.ctx, replyFooterUsageTimeout)
	defer cancel()
	report, err := reporter.GetUsage(ctx)
	if err != nil || report == nil || len(report.Buckets) == 0 {
		return nil
	}
	return report.Buckets[0].Windows
}

func replyFooterPercent(part, whole int) string {
	return fmt.Sprintf("%d%%", min(max((part*100+whole/2)/whole, 0), 100))
}

// formatReplyFooterTokens is formatStatusTokenCount without the decimal once
// the count has three digits, so a line keeps its width on a phone.
func formatReplyFooterTokens(n int) string {
	switch {
	case n >= 999_500:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 99_950:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	default:
		return formatStatusTokenCount(n)
	}
}

func formatReplyFooterElapsed(d time.Duration) string {
	secs := int(d.Seconds())
	switch {
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		return fmt.Sprintf("%dm%02ds", secs/60, secs%60)
	default:
		return fmt.Sprintf("%dh%02dm", secs/3600, secs%3600/60)
	}
}

func shortWeekday(lang Language, day time.Weekday) string {
	weekdays, _ := cronLangNames(lang)
	name := weekdays[day]
	switch lang {
	case LangChinese, LangTraditionalChinese, LangJapanese:
		return name
	default:
		return string([]rune(name)[:3])
	}
}

// gitBranch returns the branch checked out in dir or its nearest parent
// repository, the short commit id when HEAD is detached, or "" outside a
// repository. It reads .git/HEAD directly, so it never waits on a git process.
func gitBranch(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for {
		gitDir := filepath.Join(dir, ".git")
		// A linked worktree has a .git file that points to the real directory.
		if data, err := os.ReadFile(gitDir); err == nil {
			target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
			if !ok {
				return ""
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(dir, target)
			}
			gitDir = target
		}
		if head, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
			ref := strings.TrimSpace(string(head))
			if branch, ok := strings.CutPrefix(ref, "ref: refs/heads/"); ok {
				return branch
			}
			return ref[:min(len(ref), 7)]
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
