package units

import (
	"strings"
	"unicode"
)

const (
	rlm = "\u200F" // right-to-left mark
	fsi = "\u2068" // first-strong isolate
	pdi = "\u2069" // pop directional isolate
)

// Iso wraps a fragment of unknown direction (an English package name, an
// operator error string) in a first-strong isolate so it keeps its own
// direction and neither reorders nor flips the neighbouring Persian text.
func Iso(s string) string {
	if s == "" {
		return s
	}
	return fsi + s + pdi
}

// RTLLines starts every line that contains Arabic-script text with an RLM so
// the whole line gets a right-to-left base direction even when its first
// strong character is Latin (for example a list bullet followed by an English
// package name). Pure-Latin lines are left alone, so English-only error
// output keeps rendering left to right. HTML tags are ignored when looking
// for the first visible character, which is why the mark goes first.
func RTLLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, rlm) || !hasArabicScript(l) {
			continue
		}
		lines[i] = rlm + l
	}
	return strings.Join(lines, "\n")
}

func hasArabicScript(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Arabic, r) && !(r >= '٠' && r <= '٩') && !(r >= '۰' && r <= '۹') {
			return true
		}
	}
	return false
}
