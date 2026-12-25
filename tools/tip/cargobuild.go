package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type cargoBuildOpts struct {
	srcDir, pkg            string
	bins, outs             []string
	depDirs, envPairs      []string
	ccBin, cxxBin, arBin   string
	cmakeBin               string
	cacheDir, rustRoot     string
	version, release, cl   string
	rev                    string
	extra                  []string
}

func runCargoBuild(args []string) int {
	fs := flag.NewFlagSet("cargo-build", flag.ContinueOnError)
	srcDir := fs.String("src", "", "upstream Rust workspace directory")
	pkg := fs.String("package", "", "optional cargo --package")
	bins := fs.String("bins", "", "comma-separated binary names to build")
	outFiles := fs.String("outs", "", "comma-separated output file paths matching --bins")
	var depDirs, envPairs multiStringFlag
	fs.Var(&depDirs, "dep-dir", "optional dependency prefix directory (repeatable)")
	fs.Var(&envPairs, "env", "optional KEY=VAL env override (repeatable)")
	ccBin := fs.String("cc", "", "optional C compiler executable path")
	cxxBin := fs.String("cxx", "", "optional C++ compiler executable path")
	arBin := fs.String("ar", "", "optional archiver executable path")
	cmakeBin := fs.String("cmake", "", "optional cmake executable path")
	cacheDir := fs.String("cache-dir", "", "optional native cache directory for cargo + sccache")
	rustRoot := fs.String("rust-root", "", "optional self-hosted @tip_rust sysroot directory")
	version := fs.String("version", "dev", "d5 stamped toolchain version")
	release := fs.String("release", "dev", "d5 release tag")
	cl := fs.String("cl", "local", "Gerrit CL number")
	rev := fs.String("rev", "dirty", "git revision")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	err := execCargoBuild(cargoBuildOpts{
		srcDir: *srcDir, pkg: *pkg,
		bins: splitNonEmpty(*bins), outs: splitNonEmpty(*outFiles),
		depDirs: depDirs, envPairs: envPairs,
		ccBin: *ccBin, cxxBin: *cxxBin, arBin: *arBin, cmakeBin: *cmakeBin,
		cacheDir: *cacheDir, rustRoot: *rustRoot,
		version: *version, release: *release, cl: *cl, rev: *rev,
		extra: fs.Args(),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "tip cargo-build:", err)
		return 1
	}
	return 0
}

func execCargoBuild(opts cargoBuildOpts) error {
	if opts.srcDir == "" || len(opts.bins) == 0 || len(opts.bins) != len(opts.outs) {
		return fmt.Errorf("require --src and matching --bins/--outs lists")
	}
	absSrc, err := filepath.Abs(opts.srcDir)
	if err != nil {
		return err
	}
	absOuts := make([]string, len(opts.outs))
	for i, o := range opts.outs {
		absOuts[i], err = filepath.Abs(o)
		if err != nil {
			return err
		}
	}
	targetDir, err := os.MkdirTemp("", "d5-cargo-target-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(targetDir) }()

	cmdArgs := []string{"build", "--release", "--locked", "--target-dir", targetDir}
	if opts.pkg != "" {
		if strings.HasPrefix(opts.pkg, "-") {
			return fmt.Errorf("invalid --package %q", opts.pkg)
		}
		cmdArgs = append(cmdArgs, "--package", opts.pkg)
	}
	for _, b := range opts.bins {
		if strings.HasPrefix(b, "-") {
			return fmt.Errorf("invalid --bins entry %q", b)
		}
		cmdArgs = append(cmdArgs, "--bin", b)
	}
	if err := validateCargoExtraArgs(opts.extra); err != nil {
		return err
	}
	cmdArgs = append(cmdArgs, opts.extra...)

	env, err := buildCargoEnv(opts, targetDir)
	if err != nil {
		return err
	}

	cargoBin := "cargo"
	if opts.rustRoot != "" {
		absRust, rerr := filepath.Abs(opts.rustRoot)
		if rerr != nil {
			return rerr
		}
		rustBinDir := filepath.Join(absRust, "bin")
		cargoBin = filepath.Join(rustBinDir, "cargo")
		env = prependPath(env, rustBinDir)
		env = withEnvOverride(env, "RUSTC", filepath.Join(rustBinDir, "rustc"))
		env = withEnvOverride(env, "CARGO", cargoBin)
		rustLib := filepath.Join(absRust, "lib")
		if prev := os.Getenv("LD_LIBRARY_PATH"); prev != "" {
			env = withEnvOverride(env, "LD_LIBRARY_PATH", rustLib+string(os.PathListSeparator)+prev)
		} else {
			env = withEnvOverride(env, "LD_LIBRARY_PATH", rustLib)
		}
	}

	cmd := exec.Command(cargoBin, cmdArgs...)
	cmd.Dir = absSrc
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cargo build: %w", err)
	}
	for i, b := range opts.bins {
		if err := copyExecFile(filepath.Join(targetDir, "release", b), absOuts[i], 0o755); err != nil {
			return err
		}
	}
	return nil
}

func buildCargoEnv(opts cargoBuildOpts, targetDir string) ([]string, error) {
	env := append(cargoBaseEnv(),
		"D5_TOOLCHAIN_VENDOR=d5-internal",
		"D5_TOOLCHAIN_RELEASE="+opts.release,
		"D5_TOOLCHAIN_CL="+opts.cl,
		"D5_TOOLCHAIN_REV="+opts.rev,
		"CARGO_TERM_COLOR=never",
	)
	if opts.cacheDir != "" {
		env = append(env,
			"CARGO_HOME="+filepath.Join(opts.cacheDir, "cargo"),
			"SCCACHE_DIR="+filepath.Join(opts.cacheDir, "sccache"),
		)
		if sc, lookErr := exec.LookPath("sccache"); lookErr == nil {
			env = append(env, "RUSTC_WRAPPER="+sc)
		}
	}
	tokens := map[string]string{
		"{TIP_VERSION}": opts.version,
		"{TIP_RELEASE}": opts.release,
	}
	if len(opts.depDirs) > 0 {
		var cppFlags, ldFlags, pkgConfig []string
		for _, d := range opts.depDirs {
			abs, err := filepath.Abs(d)
			if err != nil {
				return nil, err
			}
			key := "{DEP:" + filepath.Base(abs) + "}"
			if prev, dup := tokens[key]; dup {
				return nil, fmt.Errorf("duplicate --dep-dir basename %q (%s and %s)", filepath.Base(abs), prev, abs)
			}
			tokens[key] = abs
			if fi, err := os.Stat(filepath.Join(abs, "bin")); err == nil && fi.IsDir() {
				env = prependPath(env, filepath.Join(abs, "bin"))
			}
			if fi, err := os.Stat(filepath.Join(abs, "include")); err == nil && fi.IsDir() {
				cppFlags = append(cppFlags, "-I"+filepath.Join(abs, "include"))
			}
			for _, sub := range []string{"lib", "lib64"} {
				libDir := filepath.Join(abs, sub)
				if fi, err := os.Stat(libDir); err == nil && fi.IsDir() {
					ldFlags = append(ldFlags, "-L"+libDir)
				}
				pcDir := filepath.Join(libDir, "pkgconfig")
				if fi, err := os.Stat(pcDir); err == nil && fi.IsDir() {
					pkgConfig = append(pkgConfig, pcDir)
				}
			}
		}
		if len(cppFlags) > 0 {
			env = prependEnvSpace(env, "CPPFLAGS", strings.Join(cppFlags, " "))
		}
		if len(ldFlags) > 0 {
			env = prependEnvSpace(env, "LDFLAGS", strings.Join(ldFlags, " "))
		}
		if len(pkgConfig) > 0 {
			env = prependEnvList(env, "PKG_CONFIG_PATH", pkgConfig)
		}
	}
	if opts.ccBin != "" {
		cc, err := resolveCC(opts.ccBin)
		if err != nil {
			return nil, err
		}
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		zigCache := filepath.Join(targetDir, "zig-cache")
		env = withEnvOverride(env, "EXT_BUILD_ROOT", cwd)
		env = withEnvOverride(env, "ZIG_GLOBAL_CACHE_DIR", zigCache)
		env = withEnvOverride(env, "ZIG_LOCAL_CACHE_DIR", zigCache)
		env = withEnvOverride(env, "CC", cc)
		env = withEnvOverride(env, "CARGO_TARGET_X86_64_UNKNOWN_LINUX_GNU_LINKER", cc)
		if opts.cxxBin != "" {
			if cxx, err := filepath.Abs(opts.cxxBin); err == nil {
				env = withEnvOverride(env, "CXX", cxx)
			}
		}
		if opts.arBin != "" {
			if ar, err := filepath.Abs(opts.arBin); err == nil {
				env = withEnvOverride(env, "AR", ar)
				ranlib := filepath.Join(filepath.Dir(ar), "ranlib")
				if fi, err := os.Stat(ranlib); err == nil && !fi.IsDir() {
					env = withEnvOverride(env, "RANLIB", ranlib)
				}
			}
		}
	}
	if opts.cmakeBin != "" {
		if cm := resolveTool(opts.cmakeBin, "cmake"); cm != "" {
			env = prependPath(env, filepath.Dir(cm))
			env = withEnvOverride(env, "CMAKE", cm)
		}
	}
	for _, pair := range opts.envPairs {
		k, rawVal, ok := strings.Cut(pair, "=")
		if !ok || !identRe.MatchString(k) {
			return nil, fmt.Errorf("invalid --env entry %q", pair)
		}
		val, err := expandTokens(rawVal, tokens)
		if err != nil {
			return nil, fmt.Errorf("env[%s]: %w", k, err)
		}
		env = withEnvOverride(env, k, val)
	}
	return env, nil
}

func copyExecFile(src, dst string, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(src))
	if err != nil {
		return err
	}
	defer root.Close()
	in, err := root.Open(filepath.Base(src))
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(dir, ".tip-exec-*")
	if err != nil {
		return err
	}
	tmpPath := out.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func validateCargoExtraArgs(extra []string) error {
	for i := 0; i < len(extra); i++ {
		arg := extra[i]
		if strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("cargo extra flag %q contains control characters", arg)
		}
		switch arg {
		case "--no-default-features", "--all-features", "--offline", "--frozen", "--verbose", "-v", "--quiet", "-q":
			continue
		case "--features", "-F", "--target", "--profile", "--jobs", "-j":
			if i+1 >= len(extra) || extra[i+1] == "" || strings.HasPrefix(extra[i+1], "-") || strings.ContainsAny(extra[i+1], "\x00\r\n") {
				return fmt.Errorf("cargo flag %q requires a safe value", arg)
			}
			i++
			continue
		}
		flagName, val, ok := strings.Cut(arg, "=")
		if ok && val != "" && !strings.HasPrefix(val, "-") {
			switch flagName {
			case "--features", "-F", "--target", "--profile", "--jobs", "-j":
				continue
			}
		}
		return fmt.Errorf("disallowed cargo flag %q", arg)
	}
	return nil
}

func cargoBaseEnv() []string {
	allow := []string{
		"PATH", "HOME", "TMPDIR", "USER", "LANG", "LC_ALL", "TERM",
		"CARGO_HOME", "RUSTUP_HOME", "CC", "CXX", "AR", "LD", "RANLIB",
		"PKG_CONFIG", "PKG_CONFIG_PATH", "PKG_CONFIG_LIBDIR",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	var env []string
	for _, k := range allow {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func withEnvOverride(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+val)
}

func prependPath(env []string, dir string) []string {
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			out := append([]string(nil), env...)
			out[i] = "PATH=" + dir + string(os.PathListSeparator) + kv[5:]
			return out
		}
	}
	return append(env, "PATH="+dir)
}
