package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/config"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sui"
)

// runGoalCheck prints what the chain says about one goal, for a local program
// that must not start work for a stopped one (#162). It reads no keys, signs
// nothing and reserves nothing. No output means no answer.
func runGoalCheck(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("goal-check", flag.ContinueOnError)
	path := flags.String("config", "sentinel.yaml", "path to config file")
	id := flags.String("okr", "", "goal object ID")
	agreement := flags.Uint64("agreement", 0, "agreement version the work belongs to (0: show the current one)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *id == "" {
		return fmt.Errorf("usage: envd goal-check -config <file> -okr <id> [-agreement <n>]")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	rpc, err := sui.NewGRPCClient(cfg.SUI.RPC, cfg.SUI.GraphQLURL)
	if err != nil {
		return err
	}
	defer rpc.Close()
	return goalCheck(ctx, cfg, rpc, *id, *agreement, out)
}

func goalCheck(ctx context.Context, cfg *config.Config, rpc connectionRPC, id string, agreement uint64, out io.Writer) error {
	resolver, err := connectionResolver(cfg, rpc)
	if err != nil {
		return err
	}
	if err := rpc.CheckHostJoinChain(ctx, cfg.SUI.ChainIdentifier); err != nil {
		return err
	}
	state, err := resolver.ReadGoalState(ctx, id, agreement)
	if nodecommand.IsGoalNotFound(err) {
		return fmt.Errorf("goal %s was not found on this chain", id)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(state)
}
