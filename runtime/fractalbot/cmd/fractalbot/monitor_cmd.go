package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/monitor"
)

var monitorHTTPClient = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 10 * time.Second}

func runMonitorCommand(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	if len(args) == 0 {
		logger.Printf("monitor command requires start, test, list, show, pause, resume or stop")
		return 1
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "start":
		return runMonitorStart(ctx, cfg, args[1:], out, logger)
	case "test":
		return runMonitorTest(ctx, args[1:], out, logger)
	case "list":
		return runMonitorList(ctx, cfg, args[1:], out, logger)
	case "show", "pause", "resume", "stop":
		return runMonitorAction(ctx, cfg, strings.ToLower(strings.TrimSpace(args[0])), args[1:], out, logger)
	default:
		logger.Printf("unknown monitor subcommand: %s", args[0])
		return 1
	}
}

func runMonitorStart(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("monitor start", flag.ContinueOnError)
	fs.SetOutput(out)
	agent, name, every := fs.String("agent", "", "agent that owns this monitor"), fs.String("name", "", "unique monitor name"), fs.String("every", "", "poll interval; checks exit 0 with no output when nothing is wrong")
	stream, cooldown, quiet := fs.Bool("stream", false, "read stdout lines from a long-running command"), fs.String("cooldown", "", "minimum reminder interval"), fs.String("quiet", "", "HH:MM-HH:MM")
	timezone, timeout, expires := fs.String("timezone", "", "IANA timezone"), fs.String("timeout", "", "per-poll timeout"), fs.String("expires", "", "lifetime; 0 never expires")
	prompt, cwd := fs.String("prompt", "", "instruction for the agent"), fs.String("cwd", "", "working directory")
	replace := fs.Bool("replace", false, "replace an existing active monitor")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if len(fs.Args()) == 0 {
		logger.Printf("command after -- is required")
		return 1
	}
	working := strings.TrimSpace(*cwd)
	if working == "" {
		var err error
		working, err = os.Getwd()
		if err != nil {
			logger.Printf("current directory: %v", err)
			return 1
		}
	}
	spec := monitor.Spec{Agent: strings.TrimSpace(*agent), Name: strings.TrimSpace(*name), Argv: fs.Args(), Every: strings.TrimSpace(*every), Stream: *stream, Cooldown: strings.TrimSpace(*cooldown), Quiet: strings.TrimSpace(*quiet), Timezone: strings.TrimSpace(*timezone), Timeout: strings.TrimSpace(*timeout), Expires: strings.TrimSpace(*expires), Prompt: *prompt, Cwd: working, Path: os.Getenv("PATH"), Replace: *replace}
	if _, err := monitor.ValidateSpec(spec, time.Now()); err != nil {
		logger.Printf("%v", err)
		return 1
	}
	var response struct {
		Monitor monitor.Monitor `json:"monitor"`
	}
	if err := callMonitorAPI(ctx, cfg, http.MethodPost, "", spec, &response); err != nil {
		logger.Printf("failed to start monitor: %v", err)
		return 1
	}
	return writeMonitorJSON(out, logger, map[string]any{"status": "ok", "monitor": response.Monitor})
}

func runMonitorTest(ctx context.Context, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("monitor test", flag.ContinueOnError)
	fs.SetOutput(out)
	timeout, cwd := fs.String("timeout", "", "per-run timeout"), fs.String("cwd", "", "working directory")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if len(fs.Args()) == 0 {
		logger.Printf("command after -- is required")
		return 1
	}
	working := strings.TrimSpace(*cwd)
	if working == "" {
		var err error
		working, err = os.Getwd()
		if err != nil {
			logger.Printf("current directory: %v", err)
			return 1
		}
	}
	result, state, err := monitor.Test(ctx, fs.Args(), working, os.Getenv("PATH"), strings.TrimSpace(*timeout))
	if err != nil {
		logger.Printf("monitor test: %v", err)
		return 1
	}
	payload := map[string]any{"status": "ok", "result": state, "exit_code": result.ExitCode, "stdout": result.Stdout, "stderr": result.Stderr}
	if result.TimedOut {
		payload["timed_out"] = true
	}
	if result.SpawnErr != nil {
		payload["error"] = result.SpawnErr.Error()
	}
	if code := writeMonitorJSON(out, logger, payload); code != 0 {
		return code
	}
	if state == "failure" {
		return 1
	}
	return 0
}

func runMonitorList(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("monitor list", flag.ContinueOnError)
	fs.SetOutput(out)
	agent, all := fs.String("agent", "", "agent filter"), fs.Bool("all", false, "include stopped monitors")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	values := url.Values{}
	if strings.TrimSpace(*agent) != "" {
		values.Set("agent", strings.TrimSpace(*agent))
	}
	if *all {
		values.Set("all", "true")
	}
	var response struct {
		Monitors []monitor.Monitor `json:"monitors"`
	}
	if err := callMonitorAPI(ctx, cfg, http.MethodGet, values.Encode(), nil, &response); err != nil {
		logger.Printf("failed to list monitors: %v", err)
		return 1
	}
	if response.Monitors == nil {
		response.Monitors = []monitor.Monitor{}
	}
	return writeMonitorJSON(out, logger, map[string]any{"status": "ok", "monitors": response.Monitors})
}

func runMonitorAction(ctx context.Context, cfg *configv2.Config, action string, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("monitor "+action, flag.ContinueOnError)
	fs.SetOutput(out)
	agent, name := fs.String("agent", "", "owning agent"), fs.String("name", "", "monitor name")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if strings.TrimSpace(*agent) == "" || strings.TrimSpace(*name) == "" {
		logger.Printf("--agent and --name are required")
		return 1
	}
	if action == "show" {
		var response struct {
			Monitor monitor.Monitor `json:"monitor"`
		}
		query := url.Values{"agent": []string{strings.TrimSpace(*agent)}, "name": []string{strings.TrimSpace(*name)}}
		if err := callMonitorAPI(ctx, cfg, http.MethodGet, query.Encode(), nil, &response); err != nil {
			logger.Printf("failed to show monitor: %v", err)
			return 1
		}
		return writeMonitorJSON(out, logger, map[string]any{"status": "ok", "monitor": response.Monitor})
	}
	method := http.MethodPatch
	body := map[string]string{"agent": strings.TrimSpace(*agent), "name": strings.TrimSpace(*name), "action": action}
	if action == "stop" {
		method = http.MethodDelete
	}
	var response struct {
		Monitor monitor.Monitor `json:"monitor"`
	}
	if err := callMonitorAPI(ctx, cfg, method, "", body, &response); err != nil {
		logger.Printf("failed to %s monitor: %v", action, err)
		return 1
	}
	return writeMonitorJSON(out, logger, map[string]any{"status": "ok", "monitor": response.Monitor})
}

func callMonitorAPI(ctx context.Context, cfg *configv2.Config, method, query string, input, output any) error {
	if cfg == nil {
		return fmt.Errorf("configuration is required")
	}
	token, err := os.ReadFile(filepath.Join(cfg.Paths().Monitors(), ".token"))
	if err != nil {
		return fmt.Errorf("read monitor token: %w (is the gateway running?)", err)
	}
	endpoint := gatewayAPIEndpoint(cfg, "/api/v1/monitors")
	if query != "" {
		endpoint += "?" + query
	}
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+hex.EncodeToString(token))
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := forGateway(cfg, monitorHTTPClient).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if resp.StatusCode != http.StatusOK {
		var errorPayload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errorPayload)
		if errorPayload.Error == "" {
			errorPayload.Error = strings.TrimSpace(string(raw))
		}
		return fmt.Errorf("gateway API error (%d): %s", resp.StatusCode, errorPayload.Error)
	}
	if output != nil && len(raw) != 0 {
		if err := json.Unmarshal(raw, output); err != nil {
			return err
		}
	}
	return nil
}

func writeMonitorJSON(out io.Writer, logger *log.Logger, value any) int {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		logger.Printf("write monitor output: %v", err)
		return 1
	}
	return 0
}
