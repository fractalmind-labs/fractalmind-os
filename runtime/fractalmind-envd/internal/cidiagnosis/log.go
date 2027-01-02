package cidiagnosis

import (
	"regexp"
	"strings"
	"time"
)

type logLine struct {
	at   time.Time
	text string
}

func splitLog(raw []byte) []logLine {
	text := strings.TrimSuffix(strings.TrimPrefix(string(raw), "\ufeff"), "\n")
	var out []logLine
	var last time.Time
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if stamp, rest, ok := strings.Cut(line, " "); ok {
			if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				last, line = at, rest
			}
		} else if at, err := time.Parse(time.RFC3339Nano, line); err == nil {
			last, line = at, ""
		}
		// A line without a time belongs to the one before it.
		out = append(out, logLine{last, line})
	}
	return out
}

type pattern struct {
	kind string
	re   *regexp.Regexp
}

// How tools say that something failed. Anchored, so that a file that is only
// named "error" or "panic" is not taken for a failure.
var failures = []pattern{
	{"test_failure", regexp.MustCompile(`^\s*--- FAIL: |^(FAILED|ERROR) \S+::|^(FAIL|ERROR): test|^\s*not ok \d+|^\s*(×|✖|✕|●) \S|^test \S+ \.\.\. FAILED|^\[ FAIL +\]|^AssertionError\b|^E   `)},
	{"build_error", regexp.MustCompile(`^(\./)?[\w./@-]+\.(go|rs|c|cc|cpp|h|java|kt|swift):\d+(:\d+)?: |\berror TS\d+: |^error(\[E\d+\])?: |^SyntaxError\b|^\s*ERROR in `)},
	{"format", regexp.MustCompile(`(?i)^(gofmt needed on|would reformat|unformatted files|code style issues found)|^Diff in \S+`)},
	{"crash", regexp.MustCompile(`^panic: |^fatal error: |^Traceback \(most recent call last\)|^Segmentation fault|^signal: killed`)},
	{"dependency", regexp.MustCompile(`^\s*(ERR_PNPM_\w+|npm (ERR!|error) |ERROR: (Could not find|No matching distribution)|go: .*(: reading |unknown revision|verifying module))`)},
	{"command_error", regexp.MustCompile(`^(Error|TypeError|ReferenceError|ModuleNotFoundError|ImportError|RuntimeError|KeyError|ValueError): |^fatal: |: command not found$|^(bash|sh): `)},
}
var (
	annotation = regexp.MustCompile(`^##\[error\](.*)$`)
	exitOnly   = regexp.MustCompile(`^(Process completed with exit code \d+\.?|The process '.*' failed with exit code \d+)$`)
	external   = regexp.MustCompile(`(?i)could not resolve host|temporary failure in name resolution|\b(ECONNRESET|ECONNREFUSED|ETIMEDOUT|ENOTFOUND|EAI_AGAIN)\b|connection (reset|refused|timed out)|TLS handshake timeout|i/o timeout|\b(429 Too Many Requests|500 Internal Server Error|502 Bad Gateway|503 Service Unavailable|504 Gateway)|rate limit|lost communication with the server|runner has received a shutdown signal|no space left on device|was not found (for|in) (Ubuntu|macOS|Windows|the (registry|local cache))`)
	// GitHub prints a step's script in this color before running it.
	scriptEcho = "\x1b[36;1m"
)

type location struct {
	spans    [][2]int
	kinds    []string
	external bool
	// specific: a line says what failed, not just that something did.
	specific bool
}

// locate finds the first failure line of the failing step and, apart from it,
// the error that ended the step. Lines outside the step are not considered.
func locate(lines []logLine, failing *step) location {
	from, to := 0, len(lines)-1
	if failing != nil && !failing.StartedAt.IsZero() {
		// Step times are whole seconds, log times are not.
		start, end := failing.StartedAt, failing.CompletedAt.Add(time.Second)
		from, to = len(lines), -1
		for i, l := range lines {
			if !l.at.IsZero() && !l.at.Before(start) && (failing.CompletedAt.IsZero() || l.at.Before(end)) {
				from, to = min(from, i), max(to, i)
			}
		}
	}
	if from > to {
		return location{}
	}
	// The step ends at its error; cleanup follows in the same second.
	end := -1
	for i := from; i <= to; i++ {
		if annotation.MatchString(lines[i].text) {
			end = i
			if exitOnly.MatchString(annotation.FindStringSubmatch(lines[i].text)[1]) {
				break
			}
		}
	}
	if end >= 0 {
		to = end
	}
	// The previous step can share the first second.
	for i := to; i >= from; i-- {
		if strings.HasPrefix(lines[i].text, "##[group]Run ") {
			from = i
			break
		}
	}
	first, kind := -1, ""
	for i := from; i <= to && first < 0; i++ {
		if strings.HasPrefix(lines[i].text, scriptEcho) {
			continue
		}
		text := ansi.ReplaceAllString(lines[i].text, "")
		for _, p := range failures {
			if p.re.MatchString(text) {
				first, kind = i, p.kind
				break
			}
		}
		if m := annotation.FindStringSubmatch(text); first < 0 && m != nil && !exitOnly.MatchString(m[1]) {
			first, kind = i, "step_error"
		}
	}
	out := location{}
	if first >= 0 {
		out.specific = true
		out.kinds = append(out.kinds, kind)
		stop := min(first+8, to)
		// A message without a time continues the line before it.
		for stop < to && stop < first+20 && lines[stop+1].at.Equal(lines[first].at) && kind == "step_error" {
			stop++
		}
		if kind == "step_error" {
			stop = min(stop, first+2)
			if stop < len(lines)-1 && stop == to {
				if next := lines[stop+1]; next.at.Equal(lines[first].at) {
					stop++
				}
			}
		}
		out.spans = append(out.spans, [2]int{max(from, first-1), stop})
	}
	if end >= 0 && (len(out.spans) == 0 || end > out.spans[0][1]) {
		start := max(from, end-3)
		if first < 0 {
			start = max(from, end-15)
		}
		if len(out.spans) > 0 {
			start = max(start, out.spans[0][1]+1)
		}
		out.spans = append(out.spans, [2]int{start, end})
	}
	for _, span := range out.spans {
		for _, l := range lines[span[0] : span[1]+1] {
			out.external = out.external || external.MatchString(l.text)
		}
	}
	return out
}

var leads = map[string][2]string{
	"test_failure":  {"A test's expectation was not met. This can be the changed code, the test, or its environment.", "Run the named test on the tested commit and on its base."},
	"build_error":   {"The code did not compile or type-check at the named place.", "Build the tested commit at the named file and line."},
	"format":        {"A file is not formatted as the check requires.", "Run the same formatter on the named file."},
	"crash":         {"The program stopped with an unhandled error.", "Follow the stack trace on the tested commit."},
	"dependency":    {"A package could not be installed or resolved.", "Check that the named package and version still exist and that the lockfile matches."},
	"command_error": {"A command in the step ended with this error.", "Run the step's command on the tested commit."},
	"step_error":    {"The step itself reported this error.", "Read the step's script or action for the condition it reports."},
}

// explain lists leads, each tied to evidence and none of them proven.
func explain(report *Report, found location) {
	var ids []string
	for _, e := range report.Evidence {
		ids = append(ids, e.ID)
	}
	if found.external {
		report.Causes = append(report.Causes, Cause{Kind: "external_dependency", Statement: "Something outside the repository (a service, the network, the runner or an available version) may have failed.", Evidence: ids})
		report.ToVerify = append(report.ToVerify, "Whether the same commit fails again without any change, and whether the outside service or version is available.")
	}
	for _, kind := range found.kinds {
		if lead, ok := leads[kind]; ok && len(ids) > 0 {
			report.Causes = append(report.Causes, Cause{Kind: kind, Statement: lead[0], Evidence: ids[:1]})
			report.ToVerify = append(report.ToVerify, lead[1])
		}
	}
	if len(report.Causes) == 0 {
		report.Gaps = append(report.Gaps, "No cause can be suggested from these records.")
	} else {
		report.Gaps = append(report.Gaps, "The root cause is not proven by these records.")
	}
}
