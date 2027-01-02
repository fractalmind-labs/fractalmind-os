package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/ciwait"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
)

const ciWaitUsage = `ci-wait requires a command:
  preview | add   --agent <name> --run <Actions run URL> --goal <object ID> --agreement <n> --prompt <text> [--expires 24h] [--wakes 1] [--candidates-for <PR>]
  list            [--agent <name>]
  stop            --id <id> [--reason <text>]
  retry           --id <id> --attempt <n>
  report          --wake <id> --result noop|acted|notified|failed [--summary <text>] [--input-tokens <n> --output-tokens <n>]
  event           --run <Actions run URL>`

var runURL = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9-]+/[A-Za-z0-9._-]+)/actions/runs/([0-9]+)(?:/.*)?$`)

var ciWaitCall = callCIWaitAPI

func runCIWaitCommand(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fail := func(format string, values ...any) int {
		logger.Printf(format, values...)
		return 1
	}
	if len(args) == 0 {
		return fail("%s", ciWaitUsage)
	}
	fs := flag.NewFlagSet("ci-wait "+args[0], flag.ContinueOnError)
	fs.SetOutput(out)
	var (
		agent      = fs.String("agent", "", "agent to wake")
		run        = fs.String("run", "", "URL of the GitHub Actions run")
		goal       = fs.String("goal", "", "object ID of the goal the wait belongs to")
		agreement  = fs.Uint64("agreement", 0, "the goal's agreement version")
		prompt     = fs.String("prompt", "", "what to do when the run has ended")
		expires    = fs.Duration("expires", 24*time.Hour, "how long to wait at most (up to 720h)")
		wakes      = fs.Int("wakes", 1, "how many attempts of this run may wake the agent")
		candidates = fs.Int("candidates-for", 0, "also list later failures of this pull request")
		id         = fs.String("id", "", "wait ID")
		reason     = fs.String("reason", "", "why it is stopped")
		attempt    = fs.Int("attempt", 0, "attempt whose delivery failed")
		wake       = fs.String("wake", "", "wake ID from the message")
		result     = fs.String("result", "", "noop, acted, notified or failed")
		summary    = fs.String("summary", "", "one line on what was done")
		input      = fs.Int64("input-tokens", -1, "model input tokens, when known")
		output     = fs.Int64("output-tokens", -1, "model output tokens, when known")
	)
	if err := fs.Parse(args[1:]); err != nil {
		return 1
	}
	if fs.NArg() != 0 {
		return fail("unexpected argument %q", fs.Arg(0))
	}
	repository, runID := "", int64(0)
	if *run != "" {
		m := runURL.FindStringSubmatch(strings.TrimSpace(*run))
		if m == nil {
			return fail("--run must look like https://github.com/owner/repo/actions/runs/123")
		}
		repository = m[1]
		runID, _ = strconv.ParseInt(m[2], 10, 64)
	}
	method, path, body := http.MethodPost, args[0], any(nil)
	switch args[0] {
	case "add", "preview":
		if args[0] == "add" {
			path = ""
		}
		spec := ciwait.Spec{Agent: *agent, Repository: repository, RunID: runID, Goal: strings.TrimSpace(*goal), AgreementVersion: *agreement, Prompt: *prompt, Wakes: *wakes, ExpiresAt: time.Now().UTC().Add(*expires), CandidatesFor: *candidates}
		if err := spec.Validate(time.Now()); err != nil {
			return fail("%v", err)
		}
		body = spec
	case "list":
		method, path = http.MethodGet, ""
		if *agent != "" {
			path = "?agent=" + url.QueryEscape(*agent)
		}
	case "stop":
		body = map[string]string{"id": *id, "reason": *reason}
	case "retry":
		body = map[string]any{"id": *id, "attempt": *attempt}
	case "report":
		values := map[string]any{"wake": *wake, "result": *result, "summary": *summary}
		if *input >= 0 {
			values["input_tokens"] = *input
		}
		if *output >= 0 {
			values["output_tokens"] = *output
		}
		body = values
	case "event":
		if runID == 0 {
			return fail("--run is required")
		}
		body = map[string]any{"repository": repository, "run_id": runID}
	default:
		return fail("%s", ciWaitUsage)
	}
	raw, err := ciWaitCall(ctx, cfg, method, path, body)
	if err != nil {
		return fail("ci-wait %s: %v", args[0], err)
	}
	if args[0] == "preview" {
		var response struct {
			Preview ciwait.Preview `json:"preview"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return fail("ci-wait preview: %v", err)
		}
		for _, line := range response.Preview.Says {
			fmt.Fprintln(out, "- "+line)
		}
		if !response.Preview.Goal.Allowed {
			fmt.Fprintf(out, "It cannot be added now: the goal takes no new work (%s).\n", response.Preview.Goal.Reason)
		}
		return 0
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return fail("ci-wait %s: %v", args[0], err)
	}
	fmt.Fprintln(out, strings.TrimSpace(pretty.String()))
	return 0
}

func callCIWaitAPI(ctx context.Context, cfg *configv2.Config, method, path string, body any) ([]byte, error) {
	if path != "" && !strings.HasPrefix(path, "?") {
		path = "/" + path
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, gatewayAPIEndpoint(cfg, "/api/v1/ci-waits"+path), reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	// Adding asks GitHub and the chain first, which takes longer than the
	// other local calls.
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 2 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("the gateway could not be reached: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		var parsed struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &parsed)
		if parsed.Error == "" {
			parsed.Error = http.StatusText(response.StatusCode)
		}
		return nil, fmt.Errorf("%s", parsed.Error)
	}
	return raw, nil
}
