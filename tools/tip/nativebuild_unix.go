package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

//go:embed rust_bootstrap.toml.tmpl
var rustBootstrapTOMLTemplate string

func buildGit(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	if o.rustRoot != "" {
		rustBin := filepath.Join(o.rustRoot, "bin")
		rustLib := filepath.Join(o.rustRoot, "lib")
		env = prependPathEnv(env, rustBin)
		env = append(env,
			"CARGO="+filepath.Join(rustBin, "cargo"),
			"RUSTC="+filepath.Join(rustBin, "rustc"),
		)
		if prev := os.Getenv("LD_LIBRARY_PATH"); prev != "" {
			env = withEnvOverride(env, "LD_LIBRARY_PATH", rustLib+string(os.PathListSeparator)+prev)
		} else {
			env = withEnvOverride(env, "LD_LIBRARY_PATH", rustLib)
		}
	}
	srcCopy := filepath.Join(workDir, "src")
	stageDir := filepath.Join(workDir, "stage")
	if err := copyDirTree(o.srcDir, srcCopy); err != nil {
		return err
	}
	jobs := strconv.Itoa(max(runtime.NumCPU(), 1))
	makeArgs := []string{
		"-j" + jobs,
		"prefix=" + stageDir,
		"RUNTIME_PREFIX=YesPlease",
		"LDFLAGS=-Wl,-rpath,'$$ORIGIN/../lib' -Wl,-rpath,'$$ORIGIN/../../lib'",
		"NO_TCLTK=1",
		"NO_GETTEXT=1",
		"NO_PERL=1",
		"NO_PYTHON=1",
		"NO_SVN_TESTS=1",
	}
	if o.rustRoot != "" {
		makeArgs = append(makeArgs, "WITH_RUST=YesPlease")
	} else {
		makeArgs = append(makeArgs, "WITH_RUST=")
	}
	makeArgs = append(makeArgs, "install")
	if err := runTool(srcCopy, env, "make", makeArgs...); err != nil {
		return err
	}
	if err := bundleSharedLib(filepath.Join(stageDir, "lib"), "libz.so.1"); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func bundleSharedLib(libDir, soname string) error {
	if !filepath.IsLocal(soname) || filepath.Base(soname) != soname {
		return fmt.Errorf("invalid shared library name %q", soname)
	}
	for _, dir := range []string{"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu", "/lib64", "/usr/lib64"} {
		cand := filepath.Join(dir, soname)
		realPath, err := filepath.EvalSymlinks(cand)
		if err != nil {
			continue
		}
		root, err := os.OpenRoot(filepath.Dir(realPath))
		if err != nil {
			continue
		}
		f, err := root.Open(filepath.Base(realPath))
		_ = root.Close()
		if err != nil {
			continue
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			_ = f.Close()
			continue
		}
		err = writeExecReader(f, filepath.Join(libDir, soname), 0o755)
		_ = f.Close()
		return err
	}
	return fmt.Errorf("shared library %s not found on host", soname)
}

func writeExecReader(r io.Reader, dst string, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tip-lib-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func buildPgBouncer(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	srcCopy := filepath.Join(workDir, "src")
	stageDir := filepath.Join(workDir, "stage")
	if err := copyDirTree(o.srcDir, srcCopy); err != nil {
		return err
	}
	if err := runTool(srcCopy, env, "./autogen.sh"); err != nil {
		return err
	}
	if err := runTool(srcCopy, env, "./configure", "--prefix="+stageDir, "--with-openssl"); err != nil {
		return err
	}
	jobs := strconv.Itoa(max(runtime.NumCPU(), 1))
	if err := runTool(srcCopy, env, "make", "-j"+jobs, "pgbouncer"); err != nil {
		return err
	}
	binDir := filepath.Join(stageDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	if err := copyExecFile(filepath.Join(srcCopy, "pgbouncer"), filepath.Join(binDir, "pgbouncer"), 0o755); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func buildNode(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	srcCopy := filepath.Join(workDir, "src")
	stageDir := filepath.Join(workDir, "stage")
	if err := copyDirTree(o.srcDir, srcCopy); err != nil {
		return err
	}
	if err := runTool(srcCopy, env, "python3", "./configure.py",
		"--prefix="+stageDir, "--dest-cpu=x64", "--dest-os=linux",
		"--release-urlbase=https://toolchains.d5static.ca/node/",
	); err != nil {
		return err
	}
	jobs := strconv.Itoa(max(runtime.NumCPU(), 1))
	if err := runTool(srcCopy, env, "make", "-j"+jobs); err != nil {
		return err
	}
	if err := runTool(srcCopy, env, "make", "install"); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func buildPython(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	srcCopy := filepath.Join(workDir, "src")
	stageDir := filepath.Join(workDir, "stage")
	if err := copyDirTree(o.srcDir, srcCopy); err != nil {
		return err
	}
	cfgArgs := []string{
		"--prefix=" + stageDir,
		"--disable-shared",
		"--with-ensurepip=install",
		"--disable-test-modules",
	}
	if err := runTool(srcCopy, env, "./configure", cfgArgs...); err != nil {
		return err
	}
	jobs := strconv.Itoa(max(runtime.NumCPU(), 1))
	if err := runTool(srcCopy, env, "make", "-j"+jobs); err != nil {
		return err
	}
	if err := runTool(srcCopy, env, "make", "install"); err != nil {
		return err
	}
	binDir := filepath.Join(stageDir, "bin")
	pythonLink := filepath.Join(binDir, "python")
	if _, err := os.Lstat(pythonLink); os.IsNotExist(err) {
		if err := os.Symlink("python3", pythonLink); err != nil {
			return err
		}
	}
	if err := rewritePythonShebangs(binDir, stageDir); err != nil {
		return err
	}
	if err := prunePythonStage(stageDir); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func rewritePythonShebangs(binDir, stageDir string) error {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return err
	}
	prefix := []byte("#!" + filepath.Join(stageDir, "bin", "python"))
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		p := filepath.Join(binDir, e.Name())
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		head := make([]byte, len(prefix))
		n, _ := f.Read(head)
		_ = f.Close()
		if n < len(prefix) || !bytes.Equal(head, prefix) {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_, rest, hasNL := bytes.Cut(data, []byte("\n"))
		updated := []byte("#!/usr/bin/env python3")
		if hasNL {
			updated = append(updated, '\n')
			updated = append(updated, rest...)
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if err := os.WriteFile(p, updated, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func prunePythonStage(stageDir string) error {
	pyDirs, err := filepath.Glob(filepath.Join(stageDir, "lib", "python*"))
	if err != nil {
		return err
	}
	for _, pyDir := range pyDirs {
		for _, rel := range []string{
			"test",
			filepath.Join("idlelib", "idle_test"),
			filepath.Join("tkinter", "test"),
			filepath.Join("unittest", "test"),
		} {
			if err := os.RemoveAll(filepath.Join(pyDir, rel)); err != nil {
				return err
			}
		}
	}
	var caches []string
	err = filepath.WalkDir(stageDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "__pycache__" {
			caches = append(caches, p)
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range caches {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

func buildRust(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	var extraPath []string
	for _, bin := range []string{o.cmakeBin, o.ninjaBin} {
		if bin != "" {
			extraPath = append(extraPath, filepath.Dir(bin))
		}
	}
	if len(extraPath) > 0 {
		env = prependPathEnv(env, extraPath...)
	}
	rustSrc := o.srcDir
	if sha := strings.ToLower(strings.TrimSpace(o.upstreamSHA)); sha != "" {
		if !isLowerHexSHA(sha, 40) {
			return fmt.Errorf("invalid rust upstream SHA %q: want 40 hex chars", sha)
		}
		rustSrc = filepath.Join(workDir, "rust-src")
		if err := os.MkdirAll(rustSrc, 0o755); err != nil {
			return err
		}
		safeGit := []string{
			"-c", "core.hooksPath=/dev/null",
			"-c", "core.fsmonitor=false",
			"-c", "protocol.allow=never",
			"-c", "protocol.https.allow=always",
		}
		for _, args := range [][]string{
			{"init", "-q"},
			{"remote", "add", "origin", "https://github.com/rust-lang/rust.git"},
			{"fetch", "--depth=1", "origin", sha},
			{"checkout", "--detach", "-q", "FETCH_HEAD"},
			{"submodule", "update", "--init", "--recursive", "--depth=1"},
		} {
			if err := runTool(rustSrc, env, "git", append(safeGit, args...)...); err != nil {
				return err
			}
		}
	}
	stageDir := filepath.Join(workDir, "stage")
	cfgPath := filepath.Join(workDir, "bootstrap.toml")
	cfg := strings.NewReplacer(
		"__DESCRIPTION__", strconv.Quote("d5-internal ("+o.release+")"),
		"__PREFIX__", strconv.Quote(stageDir),
	).Replace(rustBootstrapTOMLTemplate)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		return err
	}
	if err := runTool(workDir, env, "python3", filepath.Join(rustSrc, "x.py"), "install", "--config", cfgPath, "--stage", "1"); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func isLowerHexSHA(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
