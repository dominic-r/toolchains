package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

func (nc *nativeEnv) runMeson(spec *nativeSpec) error {
	if nc.meson == "" || nc.ninja == "" {
		return fmt.Errorf("meson (%q) and ninja (%q) are required", nc.meson, nc.ninja)
	}
	if len(spec.BuildTargets) == 0 {
		return fmt.Errorf("meson build requires non-empty build_targets")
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
	nc.env = prependPath(nc.env, filepath.Dir(nc.ninja))
	if pcPath := envLookup(nc.env, "PKG_CONFIG_PATH"); pcPath != "" {
		// Isolate pkg-config to declared dep_dirs so meson never picks up host Debian .pc files.
		nc.env = withEnvOverride(nc.env, "PKG_CONFIG_LIBDIR", pcPath)
	}

	buildDir := filepath.Join(nc.work, "build")
	setupArgs := []string{
		nc.meson, "setup", buildDir, nc.src,
		"--prefix=" + nc.stage,
		"--buildtype=release",
	}
	for _, k := range sortedKeys(spec.MesonOptions) {
		if k == "" || strings.ContainsAny(k, "= \t\n") {
			return fmt.Errorf("invalid meson_options key %q", k)
		}
		val, err := expandTokens(spec.MesonOptions[k], tokens)
		if err != nil {
			return fmt.Errorf("meson_options[%s]: %w", k, err)
		}
		setupArgs = append(setupArgs, fmt.Sprintf("-D%s=%s", k, val))
	}
	if err := nc.runCmd(nc.work, nil, "python3", setupArgs...); err != nil {
		return err
	}
	ninjaArgs := append([]string{"-C", buildDir}, spec.BuildTargets...)
	if err := nc.runCmd(nc.work, nil, nc.ninja, ninjaArgs...); err != nil {
		return err
	}
	if err := stageFileMap(buildDir, nc.stage, spec.StageBuildBins, 0o755, false); err != nil {
		return err
	}
	if err := applyPostInstall(nc.stage, nc.depDirs, spec); err != nil {
		return err
	}
	return finishOut(nc.stage, nc.out)
}
