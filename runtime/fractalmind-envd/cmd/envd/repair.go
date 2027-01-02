package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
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
func runRepair(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("use repair make, repair show or repair clean")
	}
	flags := flag.NewFlagSet("repair "+args[0], flag.ContinueOnError)
	copies := flags.String("copies", "", "absolute directory for throwaway copies, outside the clone")
	var repository, clone, base, paths, kind, name, hash string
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
	case "clean":
		if err := isolatedrepair.Clean(*copies, name, hash); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "deleted "+name)
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(report)
}
