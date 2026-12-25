package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const smokeRunTimeout = 120 * time.Second

// smokeTestExtraEnv is populated only by smoke_test.go so unit tests can invoke
// the test binary while production smoke runs keep a strictly isolated environment.
var smokeTestExtraEnv []string

// smokeCheck is one entry of a tip smoke spec. Paths are relative to the unpacked tree.
type smokeCheck struct {
	File          string            `json:"file,omitempty"`
	Run           []string          `json:"run,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Stdin         string            `json:"stdin,omitempty"`
	ExpectFailure bool              `json:"expect_failure,omitempty"`
	Stdout        *string           `json:"stdout,omitempty"`
	StdoutFile    string            `json:"stdout_file,omitempty"`
	Contains      string            `json:"contains,omitempty"`
	Wasm          string            `json:"wasm,omitempty"`
	Exports       []string          `json:"exports,omitempty"`
	Imports       []string          `json:"imports,omitempty"`
}

func runSmoke(args []string) int {
	if len(args) != 2 {
		usage()
	}
	problems, err := smoke(args[0], args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "tip smoke:", err)
		return 1
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, "tip smoke: "+p)
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}

func smoke(archive, specFile string) ([]string, error) {
	checks, err := readSmokeSpec(specFile)
	if err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp("", "tip-smoke-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	tree := filepath.Join(work, "tree")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(archive); err == nil && fi.IsDir() {
		if err := copyTree(archive, tree); err != nil {
			return nil, fmt.Errorf("stage %s: %w", archive, err)
		}
	} else {
		if err := unpack(archive, tree); err != nil {
			return nil, fmt.Errorf("unpack %s: %w", archive, err)
		}
	}

	var problems []string
	for _, c := range checks {
		if err := c.run(tree, work); err != nil {
			spec, _ := json.Marshal(c)
			problems = append(problems, fmt.Sprintf("%s: %v", spec, err))
		}
	}
	return problems, nil
}

func readSmokeSpec(path string) ([]smokeCheck, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var checks []smokeCheck
	if err := d.Decode(&checks); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(checks) == 0 {
		return nil, fmt.Errorf("%s: no checks", path)
	}
	for i, c := range checks {
		if err := c.validate(); err != nil {
			return nil, fmt.Errorf("%s: check %d: %w", path, i, err)
		}
	}
	return checks, nil
}

func (c smokeCheck) validate() error {
	expects := 0
	for _, set := range []bool{c.Stdout != nil, c.StdoutFile != "", c.Contains != ""} {
		if set {
			expects++
		}
	}
	wasm := len(c.Exports) > 0 || len(c.Imports) > 0
	runOpts := len(c.Env) > 0 || c.Stdin != "" || c.ExpectFailure
	switch {
	case c.Wasm != "" && (c.File != "" || len(c.Run) > 0 || expects > 0 || runOpts):
		return errors.New(`"wasm" takes only "exports" and "imports"`)
	case c.Wasm != "" && !wasm:
		return errors.New(`"wasm" takes "exports", "imports" or both`)
	case c.Wasm != "":
		return nil
	case wasm:
		return errors.New(`"exports" and "imports" need "wasm"`)
	case c.File != "" && (len(c.Run) > 0 || expects > 0 || runOpts):
		return errors.New(`"file" takes no "run", "stdout", "stdout_file" or "contains"`)
	case c.File != "":
		return nil
	case len(c.Run) == 0:
		return errors.New(`set "file", "run" or "wasm"`)
	case c.ExpectFailure && expects > 1:
		return errors.New(`"expect_failure" takes at most one of "stdout", "stdout_file" or "contains"`)
	case !c.ExpectFailure && expects != 1:
		return errors.New(`"run" takes exactly one of "stdout", "stdout_file" or "contains"`)
	}
	return nil
}

func (c smokeCheck) run(tree, work string) error {
	root, err := os.OpenRoot(tree)
	if err != nil {
		return err
	}
	defer root.Close()
	if c.File != "" {
		if !filepath.IsLocal(c.File) {
			return fmt.Errorf("file %q escapes archive root", c.File)
		}
		_, err := root.Stat(c.File)
		return err
	}
	if c.Wasm != "" {
		module, err := readRootFile(root, c.Wasm, maxWasmBytes)
		if err != nil {
			return err
		}
		return checkWasmModule(module, c.Exports, c.Imports)
	}
	binPath, err := confinedExecPath(tree, root, c.Run[0])
	if err != nil {
		return err
	}
	homeDir := filepath.Join(work, "home")
	tmpDir := filepath.Join(work, "tmp")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), smokeRunTimeout)
	defer cancel()
	absTree, err := filepath.Abs(tree)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, binPath, c.Run[1:]...)
	cmd.Dir = tree
	env := append([]string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + homeDir,
		"TMPDIR=" + tmpDir,
	}, smokeTestExtraEnv...)
	for _, k := range sortedKeys(c.Env) {
		env = withEnvOverride(env, k, strings.ReplaceAll(c.Env[k], "{TREE}", absTree))
	}
	cmd.Env = env
	if c.Stdin != "" {
		cmd.Stdin = strings.NewReader(c.Stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	both := stdout.String() + stderr.String()
	if c.ExpectFailure {
		if err == nil {
			return fmt.Errorf("command succeeded unexpectedly; output:\n%s", both)
		}
		if c.Contains != "" && !strings.Contains(both, c.Contains) {
			return fmt.Errorf("failure output does not contain %q; output:\n%s", c.Contains, both)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("%v; output:\n%s", err, both)
	}
	got := strings.TrimSpace(stdout.String())
	switch {
	case c.Stdout != nil:
		if want := strings.TrimSpace(*c.Stdout); got != want {
			return fmt.Errorf("stdout %q, want %q", got, want)
		}
	case c.StdoutFile != "":
		data, err := readRootFile(root, c.StdoutFile, 1<<20)
		if err != nil {
			return err
		}
		if want := strings.TrimSpace(string(data)); got != want {
			return fmt.Errorf("stdout %q, want %q from %s", got, want, c.StdoutFile)
		}
	case !strings.Contains(both, c.Contains):
		return fmt.Errorf("output does not contain %q; output:\n%s", c.Contains, both)
	}
	return nil
}

func confinedExecPath(tree string, root *os.Root, rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("run binary %q must stay inside archive root", rel)
	}
	fi, err := root.Stat(rel)
	if err != nil {
		return "", fmt.Errorf("run binary %q: %w", rel, err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("run binary %q is not an executable file", rel)
	}
	realTree, err := filepath.EvalSymlinks(tree)
	if err != nil {
		return "", err
	}
	binPath := filepath.Join(tree, rel)
	realBin, err := filepath.EvalSymlinks(binPath)
	if err != nil {
		return "", fmt.Errorf("run binary %q: %w", rel, err)
	}
	relReal, err := filepath.Rel(realTree, realBin)
	if err != nil || !filepath.IsLocal(relReal) {
		return "", fmt.Errorf("run binary %q escapes archive root", rel)
	}
	return binPath, nil
}

func readRootFile(root *os.Root, rel string, maxBytes int64) ([]byte, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("path %q escapes archive root", rel)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d byte limit", rel, maxBytes)
	}
	return data, nil
}

// unpack extracts a .tar.gz into dir, stripping the first path component and confining writes via os.Root.
func unpack(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, name, _ := strings.Cut(strings.TrimPrefix(h.Name, "./"), "/")
		if name = strings.TrimSuffix(name, "/"); name == "" {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe tar path %q", h.Name)
		}
		if parent := filepath.Dir(name); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			err = writeEntry(root, name, h.FileInfo().Mode().Perm(), tr)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		default:
			err = fmt.Errorf("%s: unsupported tar entry type %q", h.Name, h.Typeflag)
		}
		if err != nil {
			return err
		}
	}
}

func writeEntry(root *os.Root, name string, perm os.FileMode, r io.Reader) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
