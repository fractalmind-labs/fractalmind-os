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
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
)

var routeHTTPClient = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 45 * time.Second}

func runRouteCommand(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	if len(args) == 0 {
		logger.Printf("route command requires status, switch, cooldown or handoff")
		return 1
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "status":
		return runRouteStatus(ctx, cfg, args[1:], out, logger)
	case "switch":
		return runRouteSwitch(ctx, cfg, args[1:], out, logger)
	case "cooldown":
		return runRouteCooldown(ctx, cfg, args[1:], out, logger)
	case "handoff":
		return runRouteHandoff(ctx, cfg, args[1:], out, logger)
	default:
		logger.Printf("unknown route subcommand: %s", args[0])
		return 1
	}
}

func runRouteStatus(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("route status", flag.ContinueOnError)
	fs.SetOutput(out)
	agent := fs.String("agent", "", "filter to one configured agent")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	query := ""
	if name := strings.TrimSpace(*agent); name != "" {
		query = url.Values{"agent": []string{name}}.Encode()
	}
	var resp struct {
		Status string                    `json:"status"`
		Routes []router.AgentRouteStatus `json:"routes"`
	}
	if err := callRouteAPI(ctx, cfg, http.MethodGet, "/api/v1/routes", query, nil, &resp); err != nil {
		logger.Printf("failed to query route status: %v", err)
		return 1
	}
	if *asJSON {
		return writeRouteJSON(out, logger, resp)
	}
	for _, r := range resp.Routes {
		fmt.Fprintf(out, "Agent %s: active=%s (%s) sticky=%t\n", r.Agent, r.ActiveBackend, r.ActiveRuntime, r.Sticky)
		for _, b := range r.Backends {
			mark := " "
			if b.Active {
				mark = "*"
			}
			line := fmt.Sprintf("  %s %s (%s", mark, b.ID, b.Runtime)
			if b.Provider != "" {
				line += "/" + b.Provider
			}
			line += fmt.Sprintf("): presence=%s health=%s", b.Presence, b.Health)
			if b.CooldownUntil != "" {
				line += fmt.Sprintf(" cooldown_until=%s (%s)", b.CooldownUntil, b.CooldownReason)
			}
			fmt.Fprintln(out, line)
		}
		if r.LastSwitch != nil {
			fmt.Fprintf(out, "  last_switch: %s -> %s at %s (%s: %s)\n", r.LastSwitch.FromBackend, r.LastSwitch.ToBackend, r.LastSwitch.At.UTC().Format(time.RFC3339), r.LastSwitch.Trigger, r.LastSwitch.Reason)
			if r.LastSwitch.HandoffMarkdownPath != "" {
				fmt.Fprintf(out, "  handoff: %s\n", r.LastSwitch.HandoffMarkdownPath)
			}
		}
	}
	return 0
}

func runRouteSwitch(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("route switch", flag.ContinueOnError)
	fs.SetOutput(out)
	agent := fs.String("agent", "", "configured agent name")
	to := fs.String("to", "", "target backend ID or runtime")
	reason := fs.String("reason", "", "reason for switching")
	noQuiesce := fs.Bool("no-quiesce", false, "do not stop/quiesce the outgoing backend")
	noBootstrap := fs.Bool("no-bootstrap", false, "do not send an immediate recovery prompt to the new backend")
	cooldownPrev := fs.Duration("cooldown-previous", 0, "optional cooldown duration to apply to the outgoing backend")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	agentName := strings.TrimSpace(*agent)
	target := strings.TrimSpace(*to)
	if agentName == "" || target == "" {
		logger.Printf("--agent and --to are required")
		return 1
	}
	if *cooldownPrev < 0 {
		logger.Printf("--cooldown-previous must not be negative")
		return 1
	}
	quiesce := !*noQuiesce
	bootstrap := !*noBootstrap
	payload := router.SwitchRequest{
		Agent:                   agentName,
		Backend:                 target,
		Reason:                  strings.TrimSpace(*reason),
		Quiesce:                 &quiesce,
		Bootstrap:               &bootstrap,
		CooldownPreviousSeconds: int(cooldownPrev.Seconds()),
	}
	var resp struct {
		Status string                   `json:"status"`
		Route  *router.AgentRouteStatus `json:"route"`
		Switch *router.SwitchResult     `json:"switch"`
	}
	if err := callRouteAPI(ctx, cfg, http.MethodPost, "/api/v1/routes/switch", "", payload, &resp); err != nil {
		logger.Printf("failed to switch route: %v", err)
		return 1
	}
	if *asJSON {
		return writeRouteJSON(out, logger, resp)
	}
	if resp.Switch != nil && !resp.Switch.Changed {
		fmt.Fprintf(out, "Agent %s is already active on %s\n", agentName, resp.Route.ActiveBackend)
		return 0
	}
	fmt.Fprintf(out, "Switched agent %s to %s (%s)\n", agentName, resp.Route.ActiveBackend, resp.Route.ActiveRuntime)
	if resp.Switch != nil {
		if resp.Switch.HandoffMarkdownPath != "" {
			fmt.Fprintf(out, "Handoff: %s\n", resp.Switch.HandoffMarkdownPath)
		}
		if resp.Switch.PreviousTranscriptPath != "" {
			fmt.Fprintf(out, "Previous transcript: %s\n", resp.Switch.PreviousTranscriptPath)
		}
		if resp.Switch.BootstrapDelivered {
			fmt.Fprintln(out, "Recovery bootstrap delivered to active backend")
		} else if resp.Switch.BootstrapError != "" {
			fmt.Fprintf(out, "Warning: bootstrap deferred (%s)\n", resp.Switch.BootstrapError)
		}
	}
	return 0
}

func runRouteCooldown(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("route cooldown", flag.ContinueOnError)
	fs.SetOutput(out)
	agent := fs.String("agent", "", "configured agent name")
	backend := fs.String("backend", "", "backend ID or runtime")
	duration := fs.Duration("duration", 0, "cooldown duration (default: backend/agent config)")
	reason := fs.String("reason", "quota_exhausted", "cooldown reason")
	failover := fs.Bool("failover", false, "immediately switch to next healthy backend if this backend is active")
	clear := fs.Bool("clear", false, "clear an active cooldown")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	agentName := strings.TrimSpace(*agent)
	backendRef := strings.TrimSpace(*backend)
	if agentName == "" || backendRef == "" {
		logger.Printf("--agent and --backend are required")
		return 1
	}
	if *duration < 0 {
		logger.Printf("--duration must not be negative")
		return 1
	}
	payload := router.CooldownRequest{
		Agent:           agentName,
		Backend:         backendRef,
		DurationSeconds: int(duration.Seconds()),
		Reason:          strings.TrimSpace(*reason),
		Clear:           *clear,
		Failover:        *failover,
	}
	var resp struct {
		Status string                   `json:"status"`
		Route  *router.AgentRouteStatus `json:"route"`
		Switch *router.SwitchResult     `json:"switch"`
	}
	if err := callRouteAPI(ctx, cfg, http.MethodPost, "/api/v1/routes/cooldown", "", payload, &resp); err != nil {
		logger.Printf("failed to update backend cooldown: %v", err)
		return 1
	}
	if *asJSON {
		return writeRouteJSON(out, logger, resp)
	}
	if *clear {
		fmt.Fprintf(out, "Cleared cooldown for %s/%s (active=%s)\n", agentName, backendRef, resp.Route.ActiveBackend)
		return 0
	}
	if resp.Switch != nil && resp.Switch.Changed {
		fmt.Fprintf(out, "Marked %s/%s in cooldown and failed over to %s (%s)\n", agentName, backendRef, resp.Route.ActiveBackend, resp.Route.ActiveRuntime)
		if resp.Switch.HandoffMarkdownPath != "" {
			fmt.Fprintf(out, "Handoff: %s\n", resp.Switch.HandoffMarkdownPath)
		}
		return 0
	}
	fmt.Fprintf(out, "Marked %s/%s in cooldown (active=%s)\n", agentName, backendRef, resp.Route.ActiveBackend)
	return 0
}

func runRouteHandoff(ctx context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("route handoff", flag.ContinueOnError)
	fs.SetOutput(out)
	agent := fs.String("agent", "", "configured agent name")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	agentName := strings.TrimSpace(*agent)
	if agentName == "" {
		logger.Printf("--agent is required")
		return 1
	}
	query := url.Values{"agent": []string{agentName}}.Encode()
	var resp struct {
		Status  string                `json:"status"`
		Handoff *router.HandoffRecord `json:"handoff"`
	}
	if err := callRouteAPI(ctx, cfg, http.MethodGet, "/api/v1/routes/handoff", query, nil, &resp); err != nil {
		logger.Printf("failed to read route handoff: %v", err)
		return 1
	}
	if *asJSON {
		return writeRouteJSON(out, logger, resp)
	}
	h := resp.Handoff
	if h == nil {
		fmt.Fprintf(out, "No handoff recorded for %s\n", agentName)
		return 0
	}
	fmt.Fprintf(out, "Agent %s last switch: %s (%s) -> %s (%s) at %s\n", h.Agent, h.FromBackend, h.FromRuntime, h.ToBackend, h.ToRuntime, h.SwitchedAt)
	fmt.Fprintf(out, "Reason: %s (%s)\n", h.Reason, h.Trigger)
	if h.MarkdownPath != "" {
		fmt.Fprintf(out, "Handoff file: %s\n", h.MarkdownPath)
	}
	if h.PreviousContext.TranscriptPath != "" {
		fmt.Fprintf(out, "Previous transcript: %s\n", h.PreviousContext.TranscriptPath)
	}
	fmt.Fprintf(out, "Recorded thread turns: %d\n", len(h.RecentThreadTurns))
	return 0
}

func callRouteAPI(ctx context.Context, cfg *configv2.Config, method, path, query string, input, output any) error {
	endpoint := gatewayAPIEndpoint(cfg, path)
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
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := forGateway(cfg, routeHTTPClient).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if resp.StatusCode != http.StatusOK {
		var errPayload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errPayload)
		msg := strings.TrimSpace(errPayload.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("gateway API error (%d): %s", resp.StatusCode, msg)
	}
	if output != nil && len(raw) > 0 {
		return json.Unmarshal(raw, output)
	}
	return nil
}

func writeRouteJSON(out io.Writer, logger *log.Logger, value any) int {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		logger.Printf("write route output: %v", err)
		return 1
	}
	return 0
}
