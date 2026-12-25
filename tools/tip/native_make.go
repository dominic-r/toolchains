package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (nc *nativeEnv) runMake(spec *nativeSpec) error {
	workSrc, err := nc.stageSrc()
	if err != nil {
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
		args = append(args, k+"="+spec.MakeVars[k])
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
	if len(spec.BundleSharedLibs) > 0 {
		if err := bundleSharedLibs(nc.stage, spec.BundleSharedLibs); err != nil {
			return err
		}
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
	if spec.RunAutogen {
		if err := nc.runCmd(workSrc, nil, "./autogen.sh"); err != nil {
			return err
		}
	}
	tokens := map[string]string{
		"{TIP_RELEASE}": nc.release,
		"{JOBS}":        nc.jobs,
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
	if err := applyPostInstall(nc.stage, spec); err != nil {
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
