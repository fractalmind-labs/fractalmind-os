package localruntime

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HealthState classifies a backend's runtime availability for failover routing.
type HealthState string

const (
	HealthHealthy        HealthState = "healthy"
	HealthQuotaExhausted HealthState = "quota_exhausted"
	HealthAuthFailed     HealthState = "auth_failed"
	HealthUnavailable    HealthState = "unavailable"
	HealthTransient      HealthState = "transient"
	HealthUnknown        HealthState = "unknown"
)

// HealthReport describes a backend's detected health and optional cooldown hint.
type HealthReport struct {
	State   HealthState `json:"state"`
	Reason  string      `json:"reason,omitempty"`
	ResetAt time.Time   `json:"reset_at,omitempty"`
	Detail  string      `json:"detail,omitempty"`
}

// NeedsFailover reports whether this health state warrants immediate failover
// without retrying the same backend.
func (r HealthReport) NeedsFailover() bool {
	return r.State == HealthQuotaExhausted || r.State == HealthAuthFailed
}

// HealthChecker is an optional adapter capability for pre-delivery health and
// quota-exhaustion checks.
type HealthChecker interface {
	CheckHealth(ctx context.Context, target Target) HealthReport
}

// Quiescer is an optional adapter capability invoked before activating a
// replacement backend so the outgoing backend stops writing to the workspace.
type Quiescer interface {
	Quiesce(ctx context.Context, target Target) error
}

// ContextSnapshot is the bounded handoff context exported from an outgoing
// backend so the replacement backend can resume without losing thread memory.
type ContextSnapshot struct {
	Runtime        string   `json:"runtime"`
	BackendID      string   `json:"backend_id,omitempty"`
	Provider       string   `json:"provider,omitempty"`
	Session        string   `json:"session,omitempty"`
	TranscriptPath string   `json:"transcript_path,omitempty"`
	PaneTail       string   `json:"pane_tail,omitempty"`
	RecentExcerpts []string `json:"recent_excerpts,omitempty"`
	CapturedAt     string   `json:"captured_at"`
}

// ContextExporter is an optional adapter capability that exports bounded recent
// session context and native transcript paths during failover or hot-switch.
type ContextExporter interface {
	ExportContext(ctx context.Context, target Target) (ContextSnapshot, error)
}

var (
	ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

	quotaPatterns = []string{
		"you have exhausted your quota",
		"you've reached your usage limit",
		"you have reached your usage limit",
		"usage limit reached",
		"reached your usage limit",
		"hit your limit",
		"rate limit exceeded",
		"rate_limit_error",
		"rate_limit_exceeded",
		"quota exceeded",
		"insufficient_quota",
		"exceeded your current quota",
		"prepaid balance is insufficient",
		"credit balance is too low",
		"too many requests",
		"http 429",
		"status 429",
		"error 429",
		"api error: 429",
		"429 too many requests",
		"resource_exhausted",
		"usage cap reached",
		"out of extra usage",
		"quota_exhausted",
	}

	authPatterns = []string{
		"unauthenticated",
		"authentication_error",
		"invalid api key",
		"invalid_api_key",
		"api key required",
		"missing api key",
		"not signed in",
		"you are not authenticated",
		"please sign in",
		"login required",
		"token expired",
		"expired token",
		"401 unauthorized",
		"http 401",
		"auth_failed",
	}

	rfc3339Pattern    = regexp.MustCompile(`\b(20\d{2}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))\b`)
	relHoursMinRegex  = regexp.MustCompile(`(?i)\b(?:resets?|try again|retry|wait|available)(?:\s+(?:in|after))?\s+(\d{1,2})\s*(?:h|hr|hrs|hour|hours)\s*(?:(\d{1,2})\s*(?:m|min|mins|minute|minutes))?\b`)
	relMinutesRegex   = regexp.MustCompile(`(?i)\b(?:resets?|try again|retry|wait|available)(?:\s+(?:in|after))?\s+(\d{1,4})\s*(?:m|min|mins|minute|minutes)\b`)
	relSecondsRegex   = regexp.MustCompile(`(?i)\b(?:resets?|try again|retry|wait|available)(?:\s+(?:in|after))?\s+(\d{1,6})\s*(?:s|sec|secs|second|seconds)\b`)
	clockTimePattern  = regexp.MustCompile(`(?i)\bresets?(?:\s+at)?\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?(?:\s*\(?(UTC|GMT)\)?)?\b`)
	maxParsedCooldown = 24 * time.Hour
	minParsedCooldown = 1 * time.Minute
)

// StripANSI removes terminal ANSI escape sequences.
func StripANSI(text string) string {
	return ansiEscapePattern.ReplaceAllString(text, "")
}

// TailLines returns at most the last maxLines lines of text.
func TailLines(text string, maxLines int) string {
	if maxLines <= 0 {
		return text
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}

// ClassifyFailureText inspects an error string or recent terminal tail for
// quota exhaustion or authentication failures, extracting any reset timestamp.
func ClassifyFailureText(text string, now time.Time) HealthReport {
	cleaned := strings.TrimSpace(StripANSI(text))
	if cleaned == "" {
		return HealthReport{State: HealthHealthy}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	lower := strings.ToLower(cleaned)
	for _, pat := range quotaPatterns {
		if strings.Contains(lower, pat) {
			return HealthReport{
				State:   HealthQuotaExhausted,
				Reason:  "quota_exhausted:" + pat,
				ResetAt: ParseResetTime(cleaned, now),
				Detail:  firstMatchingLine(cleaned, pat),
			}
		}
	}
	for _, pat := range authPatterns {
		if strings.Contains(lower, pat) {
			return HealthReport{
				State:  HealthAuthFailed,
				Reason: "auth_failed:" + pat,
				Detail: firstMatchingLine(cleaned, pat),
			}
		}
	}
	return HealthReport{State: HealthHealthy}
}

// ParseResetTime extracts an explicit reset/retry timestamp from a provider
// quota error, clamped to [1m, 24h] from now. Returns zero time if none found.
func ParseResetTime(text string, now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if m := rfc3339Pattern.FindStringSubmatch(text); len(m) == 2 {
		if parsed, err := time.Parse(time.RFC3339Nano, m[1]); err == nil {
			if clamped, ok := clampResetTime(parsed.UTC(), now); ok {
				return clamped
			}
		}
	}
	if m := relHoursMinRegex.FindStringSubmatch(text); len(m) >= 2 {
		hours, _ := strconv.Atoi(m[1])
		mins := 0
		if len(m) >= 3 && m[2] != "" {
			mins, _ = strconv.Atoi(m[2])
		}
		if d := time.Duration(hours)*time.Hour + time.Duration(mins)*time.Minute; d > 0 {
			if clamped, ok := clampResetTime(now.Add(d), now); ok {
				return clamped
			}
		}
	}
	if m := relMinutesRegex.FindStringSubmatch(text); len(m) == 2 {
		mins, _ := strconv.Atoi(m[1])
		if d := time.Duration(mins) * time.Minute; d > 0 {
			if clamped, ok := clampResetTime(now.Add(d), now); ok {
				return clamped
			}
		}
	}
	if m := relSecondsRegex.FindStringSubmatch(text); len(m) == 2 {
		secs, _ := strconv.Atoi(m[1])
		if d := time.Duration(secs) * time.Second; d > 0 {
			if clamped, ok := clampResetTime(now.Add(d), now); ok {
				return clamped
			}
		}
	}
	if m := clockTimePattern.FindStringSubmatch(text); len(m) >= 4 {
		hour, err := strconv.Atoi(m[1])
		if err == nil && hour >= 0 && hour <= 23 {
			min := 0
			if m[2] != "" {
				min, _ = strconv.Atoi(m[2])
			}
			ampm := strings.ToLower(m[3])
			if ampm == "pm" && hour < 12 {
				hour += 12
			} else if ampm == "am" && hour == 12 {
				hour = 0
			}
			if hour <= 23 && min >= 0 && min <= 59 {
				loc := now.Location()
				if strings.EqualFold(m[4], "UTC") || strings.EqualFold(m[4], "GMT") {
					loc = time.UTC
				}
				ref := now.In(loc)
				candidate := time.Date(ref.Year(), ref.Month(), ref.Day(), hour, min, 0, 0, loc)
				if !candidate.After(ref) {
					candidate = candidate.Add(24 * time.Hour)
				}
				if clamped, ok := clampResetTime(candidate.UTC(), now); ok {
					return clamped
				}
			}
		}
	}
	return time.Time{}
}

func clampResetTime(candidate, now time.Time) (time.Time, bool) {
	delta := candidate.Sub(now)
	if delta < minParsedCooldown {
		return time.Time{}, false
	}
	if delta > maxParsedCooldown {
		return now.Add(maxParsedCooldown).UTC(), true
	}
	return candidate.UTC(), true
}

func firstMatchingLine(text, needle string) string {
	lowerNeedle := strings.ToLower(needle)
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && strings.Contains(strings.ToLower(trimmed), lowerNeedle) {
			if len(trimmed) > 200 {
				return trimmed[:200]
			}
			return trimmed
		}
	}
	return ""
}
