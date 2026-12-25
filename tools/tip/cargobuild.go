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

func runCargoBuild(args []string) int {
	fs := flag.NewFlagSet("cargo-build", flag.ContinueOnError)
	srcDir := fs.String("src", "", "upstream Rust workspace directory")
	pkg := fs.String("package", "", "optional cargo --package")
	bins := fs.String("bins", "", "comma-separated binary names to build")
	outFiles := fs.String("outs", "", "comma-separated output file paths matching --bins")
	cacheDir := fs.String("cache-dir", "", "optional native cache directory for cargo + sccache")
	rustRoot := fs.String("rust-root", "", "optional self-hosted @tip_rust sysroot directory")
	release := fs.String("release", "dev", "d5 release tag")
	cl := fs.String("cl", "local", "Gerrit CL number")
	rev := fs.String("rev", "dirty", "git revision")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := execCargoBuild(*srcDir, *pkg, splitCSV(*bins), splitCSV(*outFiles), *cacheDir, *rustRoot, *release, *cl, *rev, fs.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "tip cargo-build:", err)
		return 1
	}
	return 0
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func execCargoBuild(srcDir, pkg string, bins, outs []string, cacheDir, rustRoot, release, cl, rev string, extra []string) error {
	if srcDir == "" || len(bins) == 0 || len(bins) != len(outs) {
		return fmt.Errorf("require --src and matching --bins/--outs lists")
	}
	absSrc, err := filepath.Abs(srcDir)
	if err != nil {
		return err
	}
	absOuts := make([]string, len(outs))
	for i, o := range outs {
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
	if pkg != "" {
		if strings.HasPrefix(pkg, "-") {
			return fmt.Errorf("invalid --package %q", pkg)
		}
		cmdArgs = append(cmdArgs, "--package", pkg)
	}
	for _, b := range bins {
		if strings.HasPrefix(b, "-") {
			return fmt.Errorf("invalid --bins entry %q", b)
		}
		cmdArgs = append(cmdArgs, "--bin", b)
	}
	if err := validateCargoExtraArgs(extra); err != nil {
		return err
	}
	cmdArgs = append(cmdArgs, extra...)

	env := append(cargoBaseEnv(),
		"D5_TOOLCHAIN_VENDOR=d5-internal",
		"D5_TOOLCHAIN_RELEASE="+release,
		"D5_TOOLCHAIN_CL="+cl,
		"D5_TOOLCHAIN_REV="+rev,
		"CARGO_TERM_COLOR=never",
	)
	if cacheDir != "" {
		env = append(env,
			"CARGO_HOME="+filepath.Join(cacheDir, "cargo"),
			"SCCACHE_DIR="+filepath.Join(cacheDir, "sccache"),
		)
		if sc, lookErr := exec.LookPath("sccache"); lookErr == nil {
			env = append(env, "RUSTC_WRAPPER="+sc)
		}
	}

	cargoBin := "cargo"
	if rustRoot != "" {
		absRust, rerr := filepath.Abs(rustRoot)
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
	for i, b := range bins {
		if err := copyExecFile(filepath.Join(targetDir, "release", b), absOuts[i], 0o755); err != nil {
			return err
		}
	}
	return nil
}

func copyExecFile(src, dst string, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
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
