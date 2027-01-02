package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/cidiagnosis"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/runtimeadapter"
)

// runDiagnoseCI prints one report for the person at this computer. It reads
// no keys, writes nothing and is not an on-chain run; an Agent's diagnosis goes
// through its signed command instead.
func runDiagnoseCI(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("diagnose-ci", flag.ContinueOnError)
	repository := flags.String("repo", "", "owner/repo")
	pr := flags.Int("pr", 0, "pull request number")
	run := flags.Int64("run", 0, "Actions run ID (default: the newest commit's failed run)")
	attempt := flags.Int("attempt", 0, "attempt of the run (default: latest)")
	job := flags.Int64("job", 0, "job ID of that attempt")
	sha := flags.String("sha", "", "commit the run must be for")
	checks := flags.String("check", "", "only this job name")
	sample := flags.String("sample", "", "diagnose this recorded sample file offline, instead of a repository")
	tokenEnv := flags.String("token-env", "", "environment variable with a read-only GitHub token")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *sample != "" {
		if flags.NFlag() != 1 {
			return fmt.Errorf("-sample takes no other option; it never reads a repository")
		}
		return diagnoseSample(ctx, *sample, out)
	}
	task := cidiagnosis.Task{Kind: cidiagnosis.TaskKind, Repository: *repository, PullRequest: *pr, RunID: *run, Attempt: *attempt, JobID: *job, HeadSHA: *sha}
	if strings.TrimSpace(*checks) != "" {
		task.Checks = []string{*checks}
	}
	if err := task.Validate(); err != nil {
		return fmt.Errorf("-repo owner/repo and -pr are required; -attempt and -job need -run")
	}
	source, err := runtimeadapter.NewCISource(*tokenEnv, []string{*repository})
	if err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Minute)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	reader, err := source.Reader(*repository, 50, deadline, func(ctx context.Context) error { return ctx.Err() })
	if err != nil {
		return err
	}
	return writeReport(out, cidiagnosis.Diagnose(ctx, reader, task))
}

func writeReport(out io.Writer, report cidiagnosis.Report) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

// diagnoseSample runs the same diagnosis on a recording (#161): no network,
// no credential and no chain.
func diagnoseSample(ctx context.Context, path string, out io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("the sample could not be opened")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 2<<20))
	if err != nil {
		return fmt.Errorf("the sample could not be read")
	}
	recording, err := cidiagnosis.ParseRecording(data)
	if err != nil {
		return err
	}
	report, err := cidiagnosis.Replay(ctx, recording, 20)
	if err != nil {
		return err
	}
	return writeReport(out, report)
}
