package isolatedrepair

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// gitReader runs a fixed set of Git plumbing. Objects come out raw: no hook,
// filter, attribute, lazy download or personal configuration takes part.
type gitReader struct {
	git, dir string
	// env points at a review's own index and objects; empty otherwise.
	env []string
}

func newGitReader(dir string) (*gitReader, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, errors.New("git is not installed on this Host")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil || dir == "" {
		return nil, ErrBoundary
	}
	if info, err := os.Stat(absolute); err != nil || !info.IsDir() {
		return nil, errors.New("the configured clone is not a directory")
	}
	return &gitReader{git, absolute, nil}, nil
}

func (g *gitReader) command(ctx context.Context, dir string, extra []string, args ...string) *exec.Cmd {
	fixed := []string{"--no-optional-locks", "--no-replace-objects", "--literal-pathspecs", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.quotePath=false"}
	cmd := exec.CommandContext(ctx, g.git, append(fixed, args...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="}, append(slices.Clone(g.env), extra...)...)
	return cmd
}

type blob struct {
	path string
	body []byte
}

// goFiles reads the Go files under the approved paths as the commit, or a
// tree that a review built, has them.
func (g *gitReader) goFiles(ctx context.Context, sha string, paths []string) ([]blob, int, error) {
	if out, err := g.command(ctx, g.dir, nil, "cat-file", "-t", sha).Output(); err != nil || !slices.Contains([]string{"commit", "tree"}, strings.TrimSpace(string(out))) {
		return nil, 0, errMissingCommit
	}
	out, err := g.command(ctx, g.dir, nil, append([]string{"ls-tree", "-r", "-z", "-l", "--full-tree", sha, "--"}, paths...)...).Output()
	if err != nil {
		return nil, 0, fmt.Errorf("list base commit: %w", err)
	}
	type entry struct {
		id, path string
		size     int
	}
	var entries []entry
	skipped, total := 0, 0
	for _, row := range bytes.Split(out, []byte{0}) {
		if len(row) == 0 {
			continue
		}
		meta, name, ok := strings.Cut(string(row), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 {
			return nil, 0, errors.New("unexpected tree listing")
		}
		base := name[strings.LastIndex(name, "/")+1:]
		if !strings.HasSuffix(base, ".go") || strings.HasPrefix(base, ".") {
			continue
		}
		if f[0] != "100644" && f[0] != "100755" || !ValidPath(name) || !inside(name, paths) {
			skipped++
			continue
		}
		size, err := strconv.Atoi(f[3])
		if err != nil {
			return nil, 0, errors.New("unexpected tree listing")
		}
		total += size
		if size > maxFileBytes || total > maxTotal || len(entries) == maxFiles {
			return nil, 0, errTooLarge
		}
		entries = append(entries, entry{f[2], name, size})
	}
	if len(entries) == 0 {
		return nil, skipped, nil
	}
	var ask strings.Builder
	for _, e := range entries {
		ask.WriteString(e.id + "\n")
	}
	cmd := g.command(ctx, g.dir, nil, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(ask.String())
	data, err := cmd.Output()
	if err != nil {
		return nil, 0, fmt.Errorf("read base commit: %w", err)
	}
	in := bytes.NewReader(data)
	files := make([]blob, 0, len(entries))
	for _, e := range entries {
		want := fmt.Sprintf("%s blob %d\n", e.id, e.size)
		head, body, end := make([]byte, len(want)), make([]byte, e.size), make([]byte, 1)
		if _, err := io.ReadFull(in, head); err != nil || string(head) != want {
			return nil, 0, errMissingCommit
		}
		if _, err := io.ReadFull(in, body); err != nil {
			return nil, 0, errMissingCommit
		}
		if _, err := io.ReadFull(in, end); err != nil {
			return nil, 0, errMissingCommit
		}
		files = append(files, blob{e.path, body})
	}
	return files, skipped, nil
}

func inside(name string, paths []string) bool {
	for _, p := range paths {
		if name == p || strings.HasPrefix(name, p+"/") {
			return true
		}
	}
	return false
}

// diff compares the two halves of a copy. Their names, a and b, are also the
// prefixes a patch uses.
func (g *gitReader) diff(ctx context.Context, dir string) ([]byte, error) {
	cmd := g.command(ctx, dir, []string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir)}, "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv", "--no-prefix", "--no-renames", "--", "a", "b")
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(out) > 0 {
		return out, nil
	}
	return nil, errors.New("no readable difference")
}

// applies checks the patch against the base commit in a private index, so the
// clone's own index and files are not touched.
func (g *gitReader) applies(ctx context.Context, dir, sha string) error {
	index := filepath.Join(dir, ".index")
	defer os.Remove(index)
	env := []string{"GIT_INDEX_FILE=" + index}
	if err := g.command(ctx, g.dir, env, "read-tree", sha).Run(); err != nil {
		return err
	}
	return g.command(ctx, g.dir, env, "apply", "--cached", "--check", "-p1", filepath.Join(dir, "repair.patch")).Run()
}
