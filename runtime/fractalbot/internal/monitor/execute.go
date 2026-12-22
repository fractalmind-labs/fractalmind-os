package monitor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	defaultTerminateGrace = 5 * time.Second
	defaultWaitDelay      = 2 * time.Second
	maxPollStdoutBytes    = 64 << 10
	maxStderrBytes        = 4 << 10
)

// ResolveArgv resolves the executable once, while a CLI PATH is still
// available. Commands are persisted as argv only and never go through a shell.
func ResolveArgv(argv []string, cwd, pathValue string) ([]string, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, errors.New("command after -- is required")
	}
	name := strings.TrimSpace(argv[0])
	var found string
	if filepath.IsAbs(name) {
		found = name
	} else if strings.ContainsRune(name, filepath.Separator) {
		found = filepath.Join(cwd, name)
	} else {
		for _, dir := range filepath.SplitList(pathValue) {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				found = candidate
				break
			}
		}
	}
	if found == "" {
		return nil, fmt.Errorf("command %q was not found on PATH", name)
	}
	info, err := os.Stat(found)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return nil, fmt.Errorf("command %q is not executable", name)
	}
	abs, err := filepath.Abs(found)
	if err != nil {
		return nil, err
	}
	out := append([]string(nil), argv...)
	out[0] = abs
	return out, nil
}

// ChildEnv is an explicit allow-list. In particular it never inherits the
// gateway process environment, which can contain channel credentials.
func ChildEnv(pathValue string) []string {
	names := []string{"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "TZ"}
	env := make([]string, 0, len(names)+8)
	for _, key := range names {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	for _, pair := range os.Environ() {
		key, _, ok := strings.Cut(pair, "=")
		if ok && strings.HasPrefix(key, "LC_") {
			env = append(env, pair)
		}
	}
	env = append(env, "PATH="+pathValue)
	return env
}

type CommandResult struct {
	Stdout, Stderr string
	ExitCode       int
	TimedOut       bool
	SpawnErr       error
}

// RunOnce runs one poll command and kills its whole process group when the
// deadline or parent context fires. It bounds capture without ever stopping
// pipe draining, and WaitDelay prevents an escaped descendant holding stdout
// open from consuming a scheduler slot forever.
func RunOnce(ctx context.Context, m Monitor) CommandResult {
	return runOnce(ctx, m, defaultTerminateGrace, defaultWaitDelay, nil)
}

// runOnce is shared with Scheduler so it can observe an in-flight child for
// shutdown. Tests can pass a short grace without weakening production timing.
func runOnce(ctx context.Context, m Monitor, grace, waitDelay time.Duration, started func(*exec.Cmd)) CommandResult {
	if grace <= 0 {
		grace = defaultTerminateGrace
	}
	if waitDelay <= 0 {
		waitDelay = defaultWaitDelay
	}
	cmd := exec.Command(m.Argv[0], m.Argv[1:]...)
	cmd.Dir = m.Cwd
	cmd.Env = ChildEnv(m.Path)
	prepareProcess(cmd)
	cmd.WaitDelay = waitDelay
	var stdout headBuffer
	stdout.limit = maxPollStdoutBytes
	var stderr tailBuffer
	stderr.limit = maxStderrBytes
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		return CommandResult{SpawnErr: err, ExitCode: -1}
	}
	if started != nil {
		started(cmd)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(m.TimeoutDuration())
	defer timer.Stop()
	select {
	case err := <-done:
		return commandResult(stdout.String(), stderr.String(), err, false)
	case <-ctx.Done():
		return waitAfterTerminate(cmd, done, stdout.String, stderr.String, grace, false)
	case <-timer.C:
		return waitAfterTerminate(cmd, done, stdout.String, stderr.String, grace, true)
	}
}

func waitAfterTerminate(cmd *exec.Cmd, done <-chan error, stdout, stderr func() string, grace time.Duration, timedOut bool) CommandResult {
	terminateProcess(cmd)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case err := <-done:
		return commandResult(stdout(), stderr(), err, timedOut)
	case <-timer.C:
		killProcess(cmd)
		err := <-done
		return commandResult(stdout(), stderr(), err, timedOut)
	}
}

func commandResult(stdout, stderr string, err error, timedOut bool) CommandResult {
	r := CommandResult{Stdout: stdout, Stderr: stderr, TimedOut: timedOut}
	if err == nil {
		return r
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok {
			r.ExitCode = status.ExitStatus()
		} else {
			r.ExitCode = 1
		}
		return r
	}
	r.SpawnErr = err
	r.ExitCode = -1
	return r
}

// Test reports a foreground invocation using the exact same argv, cwd and
// allow-listed environment used by the gateway. It has no gateway dependency.
func Test(ctx context.Context, argv []string, cwd, pathValue, timeout string) (CommandResult, string, error) {
	spec := Spec{Agent: "test", Name: "test", Argv: argv, Every: "10s", Cwd: cwd, Path: pathValue, Timeout: timeout, Expires: "0"}
	m, err := ValidateSpec(spec, time.Now())
	if err != nil {
		return CommandResult{}, "", err
	}
	resolved, err := ResolveArgv(m.Argv, m.Cwd, m.Path)
	if err != nil {
		return CommandResult{}, "", err
	}
	m.Argv = resolved
	r := RunOnce(ctx, m)
	if r.SpawnErr != nil || r.ExitCode != 0 || r.TimedOut {
		return r, "failure", nil
	}
	if strings.TrimSpace(r.Stdout) == "" {
		return r, "quiet", nil
	}
	return r, "event", nil
}

// headBuffer retains the beginning of stdout while continuing to drain the
// child pipe. tailBuffer does the analogue for stderr, where the newest error
// context is normally useful. Both satisfy io.Writer's full-write contract.
type headBuffer struct {
	bytes.Buffer
	limit     int
	truncated bool
}

func (b *headBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.limit <= 0 {
		return n, nil
	}
	remaining := b.limit - b.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.Buffer.Write(p[:remaining])
			b.truncated = true
		} else {
			_, _ = b.Buffer.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return n, nil
}

func (b *headBuffer) String() string {
	s := trimUTF8Tail(b.Buffer.String())
	if b.truncated {
		return capUTF8Truncated(s, b.limit)
	}
	return s
}

type tailBuffer struct {
	data      []byte
	limit     int
	truncated bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.limit <= 0 {
		return n, nil
	}
	if len(p) >= b.limit {
		b.data = append(b.data[:0], p[len(p)-b.limit:]...)
		b.truncated = true
		return n, nil
	}
	if len(b.data)+len(p) > b.limit {
		drop := len(b.data) + len(p) - b.limit
		b.data = append(b.data[:0], b.data[drop:]...)
		b.truncated = true
	}
	b.data = append(b.data, p...)
	return n, nil
}

func (b *tailBuffer) String() string {
	data := b.data
	if b.truncated {
		const marker = "[truncated monitor output]\n"
		keep := b.limit - len(marker)
		if keep <= 0 {
			return marker[:b.limit]
		}
		if len(data) > keep {
			data = data[len(data)-keep:]
		}
		for len(data) > 0 && (data[0]&0xc0) == 0x80 {
			data = data[1:]
		}
		return marker + trimUTF8Tail(string(data))
	}
	for len(data) > 0 && (data[0]&0xc0) == 0x80 {
		data = data[1:]
	}
	return trimUTF8Tail(string(data))
}

func trimUTF8Tail(s string) string {
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
