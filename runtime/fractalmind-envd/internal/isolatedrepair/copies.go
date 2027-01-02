package isolatedrepair

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const reportName = "report.json"

// outside keeps copies out of the clone, where they would show up as the
// user's own uncommitted files.
func outside(source, copies string) error {
	if copies == "" || !filepath.IsAbs(copies) {
		return errors.New("the copies directory must be an absolute path")
	}
	if err := os.MkdirAll(copies, 0o700); err != nil {
		return err
	}
	a, err := filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	b, err := filepath.EvalSymlinks(copies)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(a, b); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("the copies directory must be outside the clone")
	}
	return nil
}

func create(copies, name string) (*os.Root, error) {
	dir := filepath.Join(copies, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func write(root *os.Root, name string, data []byte) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func save(copies string, r Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Join(copies, r.Copy))
	if err != nil {
		return err
	}
	defer root.Close()
	return write(root, reportName, append(data, '\n'))
}

// Load reads what a finished repair recorded. os.ErrNotExist means there is no
// such copy; any other error means the copy is unfinished or damaged.
func Load(copies, name string) (Report, error) {
	var r Report
	if !copyName.MatchString(name) {
		return r, ErrBoundary
	}
	root, err := os.OpenRoot(filepath.Join(copies, name))
	if err != nil {
		return r, err
	}
	defer root.Close()
	data, err := root.ReadFile(reportName)
	if err != nil {
		return r, errors.New("the copy has no finished report")
	}
	if json.Unmarshal(data, &r) != nil || r.Schema != Schema || r.Copy != name {
		return r, errors.New("the copy's report is damaged")
	}
	return r, nil
}

// Clean deletes one copy that this package made. It refuses when the copy
// holds anything else, or a file that changed after the repair.
func Clean(copies, name, patchHash string) error {
	r, err := Load(copies, name)
	if err != nil {
		return err
	}
	have := ""
	if r.Patch != nil {
		have = r.Patch.SHA256
	}
	if patchHash != have {
		return errors.New("name the patch hash of this copy to confirm that it can go")
	}
	dir := filepath.Join(copies, name)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// A stopped repair records no files, so its prepared halves are checked by
	// name only: nothing but a/, b/ and the patch was ever written there.
	known := map[string]string{reportName: "", "repair.patch": have}
	for _, f := range r.Files {
		known["a/"+f.Path], known["b/"+f.Path] = f.Before, f.After
	}
	var files, dirs []string
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." {
				dirs = append(dirs, p)
			}
			return nil
		}
		hash, listed := known[p]
		if !listed && (r.Status != Blocked || !strings.HasPrefix(p, "a/") && !strings.HasPrefix(p, "b/")) || !d.Type().IsRegular() {
			return fmt.Errorf("%s was not made by this repair; the copy was kept", p)
		}
		if hash != "" {
			data, err := root.ReadFile(p)
			if err != nil {
				return err
			}
			if sum(data) != hash {
				return fmt.Errorf("%s changed after the repair; the copy was kept", p)
			}
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return err
	}
	// The report goes last, so an interrupted cleanup can be repeated.
	for _, p := range files {
		if p != reportName {
			if err := root.Remove(p); err != nil {
				return err
			}
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := root.Remove(dirs[i]); err != nil {
			return err
		}
	}
	if err := root.Remove(reportName); err != nil {
		return err
	}
	return os.Remove(dir)
}

// ReadPatch returns the patch only when it is still the one that was reported.
func ReadPatch(copies string, r Report) ([]byte, error) {
	if r.Patch == nil {
		return nil, errors.New("this repair has no patch")
	}
	root, err := os.OpenRoot(filepath.Join(copies, r.Copy))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := root.ReadFile("repair.patch")
	if err != nil {
		return nil, err
	}
	if sum(data) != r.Patch.SHA256 {
		return nil, errors.New("the patch changed after the repair")
	}
	return data, nil
}
