package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/isolatedrepair"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/runtimeadapter"
)

// runRepair makes, shows or deletes a throwaway patch for the person at this
// computer. Like diagnose-ci it reads no keys and is not an on-chain run.
//
//	envd repair make  -repo owner/repo -clone DIR -copies DIR -base SHA -paths a,b
//	envd repair show  -copies DIR -copy NAME [-patch]
//	envd repair clean -copies DIR -copy NAME -patch-hash HASH
//	envd repair review -task FILE -patch FILE -clone DIR -copies DIR
func runRepair(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("use repair make, repair show, repair clean or repair review")
	}
	flags := flag.NewFlagSet("repair "+args[0], flag.ContinueOnError)
	copies := flags.String("copies", "", "absolute directory for throwaway copies, outside the clone")
	var repository, clone, base, paths, kind, name, hash, taskFile, patchFile string
	var patch bool
	switch args[0] {
	case "make":
		flags.StringVar(&repository, "repo", "", "owner/repo")
		flags.StringVar(&clone, "clone", "", "absolute path of a clone that has the base commit; it is only read")
		flags.StringVar(&base, "base", "", "full commit SHA the patch starts from")
		flags.StringVar(&paths, "paths", "", "comma-separated files or directories the patch may change")
		flags.StringVar(&kind, "type", isolatedrepair.GoFormat, "kind of repair")
	case "show":
		flags.StringVar(&name, "copy", "", "name of the copy")
		flags.BoolVar(&patch, "patch", false, "print the patch instead of the report")
	case "clean":
		flags.StringVar(&name, "copy", "", "name of the copy")
		flags.StringVar(&hash, "patch-hash", "", "the patch's SHA-256, to confirm; empty when there is none")
	case "review":
		flags.StringVar(&taskFile, "task", "", "review task as JSON, without the patch text")
		flags.StringVar(&patchFile, "patch", "", "the patch to check; it must match the task's hash")
		flags.StringVar(&clone, "clone", "", "absolute path of the reviewer's own clone; it is only read")
	default:
		return fmt.Errorf("unknown repair command %q", args[0])
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if !filepath.IsAbs(*copies) {
		return fmt.Errorf("-copies must be an absolute path")
	}
	var report isolatedrepair.Report
	var err error
	switch args[0] {
	case "make":
		task := isolatedrepair.Task{Kind: isolatedrepair.TaskKind, Type: kind, Repository: repository, BaseSHA: base, Paths: strings.Split(paths, ",")}
		if err := task.Validate(); err != nil {
			return err
		}
		source, err := runtimeadapter.NewRepairSource(map[string]string{repository: clone}, *copies)
		if err != nil {
			return err
		}
		id := make([]byte, 8)
		if _, err := rand.Read(id); err != nil {
			return err
		}
		policy, err := source.Policy(repository, "local-"+hex.EncodeToString(id), 100)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if report, err = isolatedrepair.Repair(ctx, policy, task, func(ctx context.Context) error { return ctx.Err() }); err != nil {
			return err
		}
	case "show":
		if report, err = isolatedrepair.Load(*copies, name); err != nil {
			return err
		}
		if patch {
			data, err := isolatedrepair.ReadPatch(*copies, report)
			if err != nil {
				return err
			}
			_, err = out.Write(data)
			return err
		}
	case "review":
		review, err := reviewRepair(ctx, taskFile, patchFile, clone, *copies)
		if err != nil {
			return err
		}
		return printJSON(out, review)
	case "clean":
		if err := isolatedrepair.Clean(*copies, name, hash); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "deleted "+name)
		return err
	}
	return printJSON(out, report)
}

func printJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

// reviewRepair checks a patch against the reviewer's own clone. The report the
// maker wrote is not read.
func reviewRepair(ctx context.Context, taskFile, patchFile, clone, copies string) (isolatedrepair.Review, error) {
	var task isolatedrepair.ReviewTask
	data, err := os.ReadFile(taskFile)
	if err != nil {
		return isolatedrepair.Review{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&task); err != nil {
		return isolatedrepair.Review{}, fmt.Errorf("read the review task: %w", err)
	}
	patch, err := os.ReadFile(patchFile)
	if err != nil {
		return isolatedrepair.Review{}, err
	}
	task.Patch = string(patch)
	if err := task.Validate(); err != nil {
		return isolatedrepair.Review{}, err
	}
	source, err := runtimeadapter.NewRepairSource(map[string]string{task.Repository: clone}, copies)
	if err != nil {
		return isolatedrepair.Review{}, err
	}
	policy, err := source.Policy(task.Repository, "", 100)
	if err != nil {
		return isolatedrepair.Review{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return isolatedrepair.ReviewPatch(ctx, policy, task, func(ctx context.Context) error { return ctx.Err() })
}
