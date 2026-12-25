package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type nativeOpts struct {
	kind        string
	srcDir      string
	extraSrcDir string
	hostToolDir string
	bootJDKDir  string
	rustRoot    string
	upstreamSHA string
	outDir      string
	cmakeBin    string
	ninjaBin    string
	ccBin       string
	cxxBin      string
	arBin       string
	nativeCache string
	release     string
	buildRev    string
}

func runNativeBuild(args []string) int {
	fs := flag.NewFlagSet("native-build", flag.ContinueOnError)
	var o nativeOpts
	fs.StringVar(&o.kind, "kind", "", "build recipe: llvm-tblgen, llvm, zig-host, zig, rust, git, pgbouncer, node, python, copybara, jdk")
	fs.StringVar(&o.srcDir, "src", "", "primary upstream source directory")
	fs.StringVar(&o.extraSrcDir, "extra-src", "", "optional secondary source directory (e.g. LLVM for Zig)")
	fs.StringVar(&o.hostToolDir, "host-tool", "", "optional host tool directory")
	fs.StringVar(&o.bootJDKDir, "boot-jdk", "", "optional hermetic boot JDK root directory")
	fs.StringVar(&o.rustRoot, "rust-root", "", "optional hermetic @tip_rust toolchain root directory")
	fs.StringVar(&o.upstreamSHA, "upstream-sha", "", "optional pinned upstream git commit SHA (for recursive submodule builds)")
	fs.StringVar(&o.outDir, "out", "", "output installation directory")
	fs.StringVar(&o.cmakeBin, "cmake", "", "cmake executable")
	fs.StringVar(&o.ninjaBin, "ninja", "", "ninja executable")
	fs.StringVar(&o.ccBin, "cc", "", "C compiler executable")
	fs.StringVar(&o.cxxBin, "cxx", "", "C++ compiler executable")
	fs.StringVar(&o.arBin, "ar", "", "archiver executable")
	fs.StringVar(&o.nativeCache, "cache-dir", "", "optional native ccache/sccache directory")
	fs.StringVar(&o.release, "release", "dev", "d5 release tag")
	fs.StringVar(&o.buildRev, "rev", "dev", "git revision")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := execNativeBuild(o); err != nil {
		fmt.Fprintln(os.Stderr, "tip native-build:", err)
		return 1
	}
	return 0
}

func execNativeBuild(o nativeOpts) error {
	var err error
	if o.srcDir, err = mustAbs(o.srcDir); err != nil {
		return err
	}
	if o.outDir, err = mustAbs(o.outDir); err != nil {
		return err
	}
	for _, p := range []*string{&o.extraSrcDir, &o.hostToolDir, &o.bootJDKDir, &o.rustRoot, &o.ccBin, &o.cxxBin, &o.arBin} {
		if *p != "" {
			if *p, err = mustAbs(*p); err != nil {
				return err
			}
		}
	}
	o.ccBin = resolveCCompiler(o.ccBin)
	for _, tool := range []struct {
		ptr  *string
		name string
	}{
		{&o.cmakeBin, "cmake"},
		{&o.ninjaBin, "ninja"},
	} {
		if *tool.ptr != "" {
			if abs, aerr := filepath.Abs(*tool.ptr); aerr == nil {
				if _, serr := os.Stat(abs); serr == nil {
					*tool.ptr = abs
					continue
				}
			}
		}
		if found, lerr := exec.LookPath(tool.name); lerr == nil {
			*tool.ptr = found
		}
	}
	workDir, err := os.MkdirTemp("", "d5-native-"+o.kind+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	switch o.kind {
	case "llvm-tblgen":
		return buildLLVMTblgen(o, workDir)
	case "llvm":
		return buildLLVM(o, workDir)
	case "zig-host":
		return buildZigHost(o, workDir)
	case "zig":
		return buildZig(o, workDir)
	case "rust":
		return buildRust(o, workDir)
	case "git":
		return buildGit(o, workDir)
	case "pgbouncer":
		return buildPgBouncer(o, workDir)
	case "node":
		return buildNode(o, workDir)
	case "python":
		return buildPython(o, workDir)
	case "copybara":
		return buildCopybara(o, workDir)
	case "jdk":
		return buildJDK(o, workDir)
	default:
		return fmt.Errorf("unknown native-build --kind %q", o.kind)
	}
}

func resolveCCompiler(cc string) string {
	if filepath.Base(cc) != "c++" {
		return cc
	}
	sibling := filepath.Join(filepath.Dir(cc), "cc")
	if fi, err := os.Stat(sibling); err == nil && !fi.IsDir() {
		return sibling
	}
	return cc
}

func mustAbs(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("required path argument is empty")
	}
	return filepath.Abs(p)
}

func baseBuildEnv(workDir, nativeCache string) ([]string, []string) {
	zigCache := filepath.Join(workDir, "zig-cache")
	allow := []string{
		"PATH", "HOME", "TMPDIR", "USER", "LANG", "LC_ALL", "TERM",
		"CC", "CXX", "AR", "LD", "RANLIB", "PYTHON3", "JAVA_HOME",
		"RUSTUP_HOME", "CARGO_HOME", "XDG_CACHE_HOME", "BAZELISK_HOME",
		"PKG_CONFIG", "PKG_CONFIG_PATH", "PKG_CONFIG_LIBDIR",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	seen := make(map[string]bool, len(allow))
	var env []string
	for _, k := range allow {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			env = append(env, k+"="+v)
			seen[k] = true
		}
	}
	cacheRoot := workDir
	if nativeCache != "" {
		cacheRoot = nativeCache
	}
	if !seen["HOME"] {
		homeDir := filepath.Join(workDir, "home")
		_ = os.MkdirAll(homeDir, 0o755)
		env = append(env, "HOME="+homeDir)
	}
	if !seen["USER"] {
		env = append(env, "USER=root")
	}
	if !seen["XDG_CACHE_HOME"] {
		xdgCache := filepath.Join(cacheRoot, "xdg-cache")
		_ = os.MkdirAll(xdgCache, 0o755)
		env = append(env, "XDG_CACHE_HOME="+xdgCache)
	}
	if !seen["BAZELISK_HOME"] {
		bzHome := filepath.Join(cacheRoot, "bazelisk")
		_ = os.MkdirAll(bzHome, 0o755)
		env = append(env, "BAZELISK_HOME="+bzHome)
	}
	if cwd, err := os.Getwd(); err == nil {
		env = append(env, "EXT_BUILD_ROOT="+cwd)
	}
	env = append(env,
		"ZIG_GLOBAL_CACHE_DIR="+zigCache,
		"ZIG_LOCAL_CACHE_DIR="+zigCache,
	)
	var ccacheFlags []string
	if nativeCache != "" {
		if _, err := exec.LookPath("ccache"); err == nil {
			dir := filepath.Join(nativeCache, "ccache")
			_ = os.MkdirAll(dir, 0o755)
			env = append(env,
				"CCACHE_DIR="+dir,
				"CCACHE_NOHASHDIR=1",
				"CCACHE_SLOPPINESS=time_macros,include_file_mtime,include_file_ctime",
			)
			ccacheFlags = []string{
				"-DCMAKE_C_COMPILER_LAUNCHER=ccache",
				"-DCMAKE_CXX_COMPILER_LAUNCHER=ccache",
			}
		}
	}
	return env, ccacheFlags
}

func runTool(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", filepath.Base(name), strings.Join(args[:min(len(args), 3)], " "), err)
	}
	return nil
}

func prependPathEnv(env []string, dirs ...string) []string {
	prefix := strings.Join(dirs, string(os.PathListSeparator))
	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			out = append(out, "PATH="+prefix+string(os.PathListSeparator)+strings.TrimPrefix(kv, "PATH="))
			found = true
			continue
		}
		out = append(out, kv)
	}
	if !found {
		out = append(out, "PATH="+prefix+string(os.PathListSeparator)+"/usr/local/bin:/usr/bin:/bin")
	}
	return out
}

func replaceDir(src, dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return copyDirTree(src, dst)
}

func copyDirTree(src, dst string) error {
	srcAbs, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	srcAbs, err = filepath.Abs(srcAbs)
	if err != nil {
		return err
	}
	return filepath.WalkDir(srcAbs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcAbs, p)
		if err != nil {
			return err
		}
		if rel == "BUILD.bazel" || rel == "BUILD" || rel == "WORKSPACE" || rel == "commit.bzl" {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if filepath.IsAbs(link) {
				return fmt.Errorf("refusing absolute symlink %s -> %s", p, link)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(p), link))
			relTarget, err := filepath.Rel(srcAbs, resolved)
			if err != nil || relTarget == ".." || strings.HasPrefix(relTarget, ".."+string(filepath.Separator)) {
				return fmt.Errorf("refusing escaping symlink %s -> %s", p, link)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		return copyExecFile(p, target, info.Mode().Perm())
	})
}
