package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (nc *nativeEnv) runMake(spec *nativeSpec) error {
	workSrc, err := nc.stageSrc()
	if err != nil {
		return err
	}
	tokens, err := nc.depTokens()
	if err != nil {
		return err
	}
	tokens["{TIP_RELEASE}"] = nc.release
	tokens["{JOBS}"] = nc.jobs
	if err := nc.applyBuildEnv(spec, tokens, true); err != nil {
		return err
	}
	args := []string{"-j" + nc.jobs}
	if spec.PrefixVar != "" {
		if strings.ContainsAny(spec.PrefixVar, "= \t\n") {
			return fmt.Errorf("invalid prefix_var %q", spec.PrefixVar)
		}
		args = append(args, spec.PrefixVar+"="+nc.stage)
	}
	for _, k := range sortedKeys(spec.MakeVars) {
		if k == "" || strings.ContainsAny(k, "= \t\n") {
			return fmt.Errorf("invalid make_vars key %q", k)
		}
		val, err := expandTokens(spec.MakeVars[k], tokens)
		if err != nil {
			return fmt.Errorf("make_vars[%s]: %w", k, err)
		}
		args = append(args, k+"="+val)
	}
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
	tokens["{TIP_RELEASE}"] = nc.release
	tokens["{JOBS}"] = nc.jobs
	if err := nc.applyBuildEnv(spec, tokens, true); err != nil {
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
		makeArgs = append(makeArgs, spec.MakeTargets...)
		makeArgs = append(makeArgs, spec.MakeJobsVar+"="+nc.jobs)
	} else {
		makeArgs = append(makeArgs, "-j"+nc.jobs)
		makeArgs = append(makeArgs, spec.MakeTargets...)
	}
	if err := nc.runCmd(workSrc, nil, "make", makeArgs...); err != nil {
		return err
	}
	if len(spec.InstallTargets) > 0 {
		if err := nc.runCmd(workSrc, nil, "make", spec.InstallTargets...); err != nil {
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
