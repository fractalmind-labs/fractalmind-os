package cidiagnosis

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Logs are public to everyone with repository access, but what leaves the
// Host is less than that: anything shaped like a credential or a personal
// address is removed before a line is stored or sent to a model.
var secrets = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[abeprs]-[A-Za-z0-9-]{10,}|sk-[A-Za-z0-9_-]{16,}|npm_[A-Za-z0-9]{20,}|suiprivkey1[a-z0-9]{20,}|AIza[A-Za-z0-9_-]{30,}|(?:AKIA|ASIA)[A-Z0-9]{16})\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}`),
	regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[A-Za-z0-9+/_=.~-]{12,}`),
	regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|authorization|credential)s?["']?\s*[:=]\s*)["']?[^\s"',;]{6,}["']?`),
	regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^\s/:@]+:[^\s/@]+@`),
	regexp.MustCompile(`([?&](?:sig|signature|token|access_token|key|X-Amz-[A-Za-z-]+)=)[^&\s"']+`),
	regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+\b`),
}
var (
	ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	// A long unbroken run of mixed letters and digits is treated as a secret;
	// hashes (hex) are needed to identify commits and stay.
	opaque = regexp.MustCompile(`[A-Za-z0-9+/_-]{40,}={0,2}`)
	hexRun = regexp.MustCompile(`^(?:0x)?[0-9a-fA-F]+$`)
)

const removed = "[removed]"

// Clean removes control characters and credentials from one log line.
func Clean(line string) (string, int) {
	if !utf8.ValidString(line) {
		line = strings.ToValidUTF8(line, "?")
	}
	line = ansi.ReplaceAllString(line, "")
	line = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		// Includes direction overrides, which can make a line read differently.
		if r < 0x20 || r >= 0x7f && r < 0xa0 || r >= 0x200b && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, line)
	n := 0
	for _, pattern := range secrets {
		line = pattern.ReplaceAllStringFunc(line, func(match string) string {
			n++
			if groups := pattern.FindStringSubmatch(match); len(groups) > 1 {
				return groups[1] + removed
			}
			return removed
		})
	}
	line = opaque.ReplaceAllStringFunc(line, func(match string) string {
		if hexRun.MatchString(match) || strings.Count(match, "/") > 1 || !strings.ContainsAny(match, "0123456789") || strings.ToLower(match) == match || strings.ToUpper(match) == match {
			return match
		}
		n++
		return removed
	})
	if len(line) > 400 {
		cut := 400
		for !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = line[:cut] + "…"
	}
	return line, n
}
