package claudecode

import (
	"regexp"
	"strings"
)

// claudeModelIDRe matches ids such as claude-opus-5-6, claude-fable-5,
// claude-haiku-4-5-20251001 and claude-opus-4-7[1m].
var claudeModelIDRe = regexp.MustCompile(`^claude-([a-z]+)-(\d{1,2})(?:-(\d{1,2}))?(?:-\d{8})?(?:\[1m\])?$`)

// ModelDisplayName implements core.ModelDisplayNamer.
func (a *Agent) ModelDisplayName(model string) string {
	m := claudeModelIDRe.FindStringSubmatch(model)
	if m == nil {
		return model
	}
	name := strings.ToUpper(m[1][:1]) + m[1][1:] + " " + m[2]
	if m[3] != "" {
		name += "." + m[3]
	}
	return name
}
