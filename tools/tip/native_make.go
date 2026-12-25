package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func expandMakeVarArgs(vars map[string]string, tokens map[string]string) ([]string, error) {
	args := make([]string, 0, len(vars))
	for _, k := range sortedKeys(vars) {
		if k == "" || strings.ContainsAny(k, "= \t\n") {
			return nil, fmt.Errorf("invalid make_vars key %q", k)
		}
		val, err := expandTokens(vars[k], tokens)
		if err != nil {
			return nil, fmt.Errorf("make_vars[%s]: %w", k, err)
		}
		args = append(args, k+"="+val)
	}
	return args, nil
}

func (nc *nativeEnv) addToolTokens(tokens map[string]string) {
	tokens["{TIP_RELEASE}"] = nc.release
	tokens["{JOBS}"] = nc.jobs
	tokens["{CC}"] = nc.cc
	tokens["{CXX}"] = nc.cxx
	tokens["{AR}"] = nc.ar
}

func applyKconfigOverrides(configPath string, overrides map[string]string) error {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", configPath, err)
	}
	lines := strings.Split(string(raw), "\n")
	applied := make(map[string]bool, len(overrides))
	for _, k := range sortedKeys(overrides) {
		if !identRe.MatchString(k) {
			return fmt.Errorf("kconfig_overrides: invalid symbol %q", k)
		}
		if strings.ContainsAny(overrides[k], "\r\n") {
			return fmt.Errorf("kconfig_overrides[%s]: invalid newline", k)
		}
	}
	formatLine := func(k, v string) string {
		if v == "n" {
			return "# " + k + " is not set"
		}
		return k + "=" + v
	}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		for k, v := range overrides {
			if strings.HasPrefix(trimmed, k+"=") || trimmed == "# "+k+" is not set" {
				lines[i] = formatLine(k, v)
				applied[k] = true
				break
			}
		}
	}
	for _, k := range sortedKeys(overrides) {
		if !applied[k] {
			lines = append(lines, formatLine(k, overrides[k]))
		}
	}
	return os.WriteFile(configPath, []byte(strings.Join(lines, "\n")), 0o644)
}

func (nc *nativeEnv) runMake(spec *nativeSpec) error {
	workSrc, err := nc.stageSrc()
	if err != nil {
		return err
	}
	tokens, err := nc.depTokens()
	if err != nil {
		return err
	}
	nc.addToolTokens(tokens)
	if err := nc.applyBuildEnv(spec, tokens, true); err != nil {
		return err
	}
	makeVarArgs, err := expandMakeVarArgs(spec.MakeVars, tokens)
	if err != nil {
		return err
	}
	for _, target := range spec.PreMakeTargets {
		preArgs := append(append([]string(nil), makeVarArgs...), target)
		if err := nc.runCmd(workSrc, nil, "make", preArgs...); err != nil {
			return err
		}
	}
	if len(spec.KconfigOverrides) > 0 {
		if err := applyKconfigOverrides(filepath.Join(workSrc, ".config"), spec.KconfigOverrides); err != nil {
			return err
		}
		oldArgs := append(append([]string(nil), makeVarArgs...), "oldconfig")
		cmd := exec.Command("make", oldArgs...)
		cmd.Dir = workSrc
		cmd.Env = nc.env
		cmd.Stdin = strings.NewReader(strings.Repeat("\n", 4096))
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("make oldconfig: %w", err)
		}
	}
	args := []string{"-j" + nc.jobs}
	if spec.PrefixVar != "" {
		if strings.ContainsAny(spec.PrefixVar, "= \t\n") {
			return fmt.Errorf("invalid prefix_var %q", spec.PrefixVar)
		}
		args = append(args, spec.PrefixVar+"="+nc.stage)
	}
	args = append(args, makeVarArgs...)
	if len(spec.Rpaths) > 0 {
		if _, dup := spec.MakeVars["LDFLAGS"]; dup {
			return fmt.Errorf("cannot set both rpaths and make_vars[LDFLAGS]")
		}
		parts := make([]string, 0, len(spec.Rpaths))
		for _, rp := range spec.Rpaths {
			parts = append(parts, fmt.Sprintf("-Wl,-rpath,'%s'", strings.ReplaceAll(rp, "$", "$$")))
		}
		args = append(args, "LDFLAGS="+strings.Join(parts, " "))
	}
	if spec.EnableRustVar != "" {
		rustVar, rustVal, ok := strings.Cut(spec.EnableRustVar, "=")
		if !ok || rustVar == "" || strings.ContainsAny(rustVar, " \t\n") {
			return fmt.Errorf("invalid enable_rust_var %q", spec.EnableRustVar)
		}
		val := ""
		if nc.rustRoot != "" {
			val = rustVal
		}
		args = append(args, rustVar+"="+val)
	}
	args = append(args, spec.MakeTargets...)
	if err := nc.runCmd(workSrc, nil, "make", args...); err != nil {
		return err
	}
	if err := stageFileMap(workSrc, nc.stage, spec.InstallBins, 0o755, false); err != nil {
		return err
	}
	if err := applyPostInstall(nc.stage, nc.depDirs, spec); err != nil {
		return err
	}
	return finishOut(nc.stage, nc.out)
}

func (nc *nativeEnv) runConfigureMake(spec *nativeSpec) error {
	if len(spec.ConfigureCmd) == 0 {
		return fmt.Errorf("configure_make requires non-empty configure_cmd")
	}
	workSrc, err := nc.stageSrc()
	if err != nil {
		return err
	}
	tokens, err := nc.depTokens()
	if err != nil {
		return err
	}
	nc.addToolTokens(tokens)
	if err := nc.applyBuildEnv(spec, tokens, true); err != nil {
		return err
	}
	makeVarArgs, err := expandMakeVarArgs(spec.MakeVars, tokens)
	if err != nil {
		return err
	}
	if spec.RunAutogen {
		if err := nc.runCmd(workSrc, nil, "./autogen.sh"); err != nil {
			return err
		}
	} else {
		touchAutotoolsOutputs(workSrc)
	}
	cfgArgs := append([]string(nil), spec.ConfigureCmd[1:]...)
	if spec.PrefixFlag != "" {
		cfgArgs = append(cfgArgs, spec.PrefixFlag+nc.stage)
	}
	for _, f := range spec.ConfigureFlags {
		expanded, err := expandTokens(f, tokens)
		if err != nil {
			return fmt.Errorf("configure_flags %q: %w", f, err)
		}
		cfgArgs = append(cfgArgs, expanded)
	}
	if spec.BootJDKFlag != "" && nc.bootJDK != "" {
		cfgArgs = append(cfgArgs, spec.BootJDKFlag+"="+nc.bootJDK)
	}
	if err := nc.runCmd(workSrc, nil, spec.ConfigureCmd[0], cfgArgs...); err != nil {
		return err
	}

	var makeArgs []string
	if spec.MakeJobsVar != "" {
		makeArgs = append(makeArgs, makeVarArgs...)
		makeArgs = append(makeArgs, spec.MakeTargets...)
		makeArgs = append(makeArgs, spec.MakeJobsVar+"="+nc.jobs)
	} else {
		makeArgs = append(makeArgs, "-j"+nc.jobs)
		makeArgs = append(makeArgs, makeVarArgs...)
		makeArgs = append(makeArgs, spec.MakeTargets...)
	}
	if err := nc.runCmd(workSrc, nil, "make", makeArgs...); err != nil {
		return err
	}
	if len(spec.InstallTargets) > 0 {
		instArgs := append(append([]string(nil), makeVarArgs...), spec.InstallTargets...)
		if err := nc.runCmd(workSrc, nil, "make", instArgs...); err != nil {
			return err
		}
	}
	if nc.postInstallSrc != "" {
		postWork := filepath.Join(nc.work, "post-src")
		if err := copyTree(nc.postInstallSrc, postWork); err != nil {
			return fmt.Errorf("stage post-install src: %w", err)
		}
		for _, f := range []string{"BUILD.bazel", "BUILD", "WORKSPACE", "commit.bzl"} {
			_ = os.Remove(filepath.Join(postWork, f))
		}
		tokens["{STAGE}"] = nc.stage
		postVars, err := expandMakeVarArgs(spec.PostInstallMakeVars, tokens)
		if err != nil {
			return err
		}
		if err := nc.runCmd(postWork, nil, "make", append([]string{"-j" + nc.jobs}, postVars...)...); err != nil {
			return err
		}
		postTargets := spec.PostInstallMakeTargets
		if len(postTargets) == 0 {
			postTargets = []string{"install"}
		}
		if err := nc.runCmd(postWork, nil, "make", append(append([]string(nil), postVars...), postTargets...)...); err != nil {
			return err
		}
	}
	if err := stageFileMap(workSrc, nc.stage, spec.InstallBins, 0o755, false); err != nil {
		return err
	}
	if err := applyPostInstall(nc.stage, nc.depDirs, spec); err != nil {
		return err
	}
	if spec.OutputSubdir != "" {
		if err := validateRelPath("output_subdir", spec.OutputSubdir); err != nil {
			return err
		}
		outSrc := filepath.Join(workSrc, spec.OutputSubdir)
		fi, err := os.Stat(outSrc)
		if err != nil || !fi.IsDir() {
			return fmt.Errorf("build did not produce output_subdir %s", spec.OutputSubdir)
		}
		return finishOut(outSrc, nc.out)
	}
	return finishOut(nc.stage, nc.out)
}

// touchAutotoolsOutputs orders autotools input and generated file mtimes in the past
// (inputs < aclocal.m4 < *.h.in < configure/Makefile.in) so make does not invoke host
// aclocal/automake on pre-generated release tarballs whose files share identical timestamps.
func touchAutotoolsOutputs(root string) {
	now := time.Now()
	touch := func(p string, t time.Time) {
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
			_ = os.Chtimes(p, t, t)
		}
	}
	tInput := now.Add(-4 * time.Second)
	tAclocal := now.Add(-3 * time.Second)
	tHeader := now.Add(-2 * time.Second)
	tGen := now.Add(-1 * time.Second)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		switch {
		case strings.HasSuffix(name, ".am") || name == "configure.ac" || name == "configure.in" ||
			(strings.HasSuffix(name, ".m4") && name != "aclocal.m4"):
			touch(p, tInput)
		case name == "aclocal.m4":
			touch(p, tAclocal)
		case strings.HasSuffix(name, ".h.in"):
			touch(p, tHeader)
		case name == "configure" || name == "Makefile.in":
			touch(p, tGen)
		}
		return nil
	})
}
