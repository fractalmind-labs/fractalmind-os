package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentrequest"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/config"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/hostidentity"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/runtimeadapter"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sui"
)

func withAgentLinks(reader *nodecommand.ChainAuthorityResolver, cfg *config.Config) error {
	original := cfg.SUI.CollaborationOriginalPackageID
	if original == "" {
		original = cfg.SUI.CollaborationPackageID
	}
	return reader.WithAgentLinks(original, cfg.SUI.CollaborationRegistryID)
}

func agentLinkResolver(cfg *config.Config, rpc nodecommand.ChainObjectReader) (*nodecommand.ChainAuthorityResolver, error) {
	original := cfg.SUI.ProtocolOriginalPackageID
	if original == "" {
		original = cfg.SUI.ProtocolPackageID
	}
	reader, err := nodecommand.NewChainAuthorityResolverForPackage(rpc, cfg.SUI.ProtocolPackageID, original, okrTypeOrigin(cfg), directTypeOrigin(cfg))
	if err != nil {
		return nil, err
	}
	return reader, withAgentLinks(reader, cfg)
}

// newAgentRequestService lets this Host's bounded Agents answer others.
func newAgentRequestService(cfg *config.Config, rpc chainRuntimeRPC, signer *sui.Keypair, runner runtimeadapter.AgentRequestRunner) (*agentrequest.Service, error) {
	reader, err := agentLinkResolver(cfg, rpc)
	if err != nil {
		return nil, err
	}
	org, err := canonicalObjectID(strings.TrimSpace(cfg.SUI.OrgID))
	if err != nil {
		return nil, err
	}
	ledger, err := sui.NewAgentRequests(reader, rpc, signer, cfg.SUI.CollaborationPackageID)
	if err != nil {
		return nil, err
	}
	return agentrequest.NewService(org, reader, ledger, runner), nil
}

func handleAgentRequest(ctx context.Context, raw string, executor runtimeCommandExecutor) map[string]interface{} {
	runtime, ok := executor.(*chainRuntimeExecutor)
	if !ok || runtime == nil || runtime.agents == nil {
		return map[string]interface{}{"reply": agentrequest.Reply{Status: agentrequest.StatusRefused, Code: "agent_requests_disabled", Message: "this Host does not answer other Agents"}}
	}
	return map[string]interface{}{"reply": runtime.agents.Handle(ctx, []byte(raw))}
}

const agentsUsage = `usage:
  envd agents list -as AGENT [-config FILE]
  envd agents ask  -as AGENT (-role ROLE | -to AGENT) -action ask|status|file.read -boundary FILE [-message TEXT] [-task JSON] [-calls N] [-config FILE]

AGENT is the managed instance ID on the chain. -boundary is the JSON the person
approved for this link, such as {"file.read":["docs"]}. Without -message the
question is read from standard input.`

// runAgentsCommand is what an Agent on this Host runs to see or ask others. The
// Host key signs for it; an Agent never holds a key. Whoever can run commands as
// this Host's user can ask for any Agent here, so the links a person signs are
// what bounds it.
func runAgentsCommand(ctx context.Context, args []string, input io.Reader, output, diagnostic io.Writer) error {
	if len(args) == 0 || args[0] != "list" && args[0] != "ask" {
		return fmt.Errorf("%s", agentsUsage)
	}
	flags := flag.NewFlagSet("agents "+args[0], flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	configPath := flags.String("config", "sentinel.yaml", "path to config file")
	as := flags.String("as", "", "the managed instance that asks")
	role := flags.String("role", "", "ask whoever is online in this role")
	to := flags.String("to", "", "ask exactly this managed instance")
	action := flags.String("action", "ask", "ask, status or file.read")
	message := flags.String("message", "", "the question")
	task := flags.String("task", "", "the read task for file.read")
	boundary := flags.String("boundary", "", "file with the approved paths as JSON")
	calls := flags.Uint64("calls", 0, "tool calls allowed for this request")
	timeout := flags.Duration("timeout", 2*time.Minute, "how long the request stays open, at most 5m")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *as == "" {
		return fmt.Errorf("%s", agentsUsage)
	}
	agentID, err := canonicalObjectID(*as)
	if err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if cfg.SUI.CollaborationPackageID == "" {
		return fmt.Errorf("Agents cannot ask each other here: set sui.collaboration_package_id and sui.collaboration_registry_id")
	}
	store, err := hostidentity.OpenConfiguredStore(cfg.Identity.KeyStore, cfg.Identity.SecretServiceCollection, cfg.Identity.KeyDir)
	if err != nil {
		return err
	}
	keys, err := hostidentity.Load(store, cfg.Identity.KeyProfile)
	if err != nil {
		return fmt.Errorf("load secure Host identity: %w", err)
	}
	defer keys.Close()
	signer, err := (&chainRuntimeExecutor{keys: keys}).controlKeypair()
	if err != nil {
		return err
	}
	defer clear(signer.Private)
	rpc, err := sui.NewGRPCClient(cfg.SUI.RPC, cfg.SUI.GraphQLURL)
	if err != nil {
		return err
	}
	defer rpc.Close()
	if err = rpc.CheckHostJoinChain(ctx, cfg.SUI.ChainIdentifier); err != nil {
		return err
	}
	reader, err := agentLinkResolver(cfg, rpc)
	if err != nil {
		return err
	}
	org, err := canonicalObjectID(strings.TrimSpace(cfg.SUI.OrgID))
	if err != nil {
		return err
	}
	// The address comes from the chain, as for the control channel. No setting
	// can point this Host's proofs at another server.
	connection, err := reader.ReadHostConnection(ctx, org, signer.Public, nil)
	if err != nil {
		return err
	}
	ledger, err := sui.NewAgentRequests(reader, rpc, signer, cfg.SUI.CollaborationPackageID)
	if err != nil {
		return err
	}
	client := &agentrequest.Client{
		Endpoint: connection.Endpoint, AgentID: agentID, Signer: signer, Chain: reader, Ledger: ledger, Now: time.Now,
		Scope: agentrequest.Scope{ChainIdentifier: cfg.SUI.ChainIdentifier, OrganizationID: org, BindingID: connection.BindingID},
		HTTP:  &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if args[0] == "list" {
		listing, err := client.List(ctx)
		if err != nil {
			return err
		}
		return encoder.Encode(listing)
	}
	question, err := readQuestion(*message, *boundary, input)
	if err != nil {
		return err
	}
	question.Role, question.Action, question.Task, question.MaxCalls, question.Timeout = *role, *action, *task, *calls, *timeout
	if *to != "" {
		if question.To, err = canonicalObjectID(*to); err != nil {
			return err
		}
	}
	answer, err := client.Ask(ctx, question)
	if answer.RequestID != "" {
		if encodeErr := encoder.Encode(answer); encodeErr != nil && err == nil {
			err = encodeErr
		}
	}
	return err
}

func readQuestion(message, boundaryFile string, input io.Reader) (agentrequest.Question, error) {
	var question agentrequest.Question
	if boundaryFile == "" {
		return question, fmt.Errorf("-boundary is required: the chain holds only the hash of the approved paths")
	}
	raw, err := os.ReadFile(boundaryFile)
	if err != nil {
		return question, err
	}
	if len(raw) > 64<<10 || agentrequest.Decode(raw, &question.Paths) != nil {
		return question, fmt.Errorf("-boundary must hold the approved paths as JSON")
	}
	if message == "" {
		text, err := io.ReadAll(io.LimitReader(input, 4097))
		if err != nil {
			return question, err
		}
		message = strings.TrimSpace(string(text))
	}
	question.Message = message
	return question, nil
}
