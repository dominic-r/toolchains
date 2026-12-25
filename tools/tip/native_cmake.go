package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (nc *nativeEnv) runCMake(spec *nativeSpec) error {
	if nc.cmake == "" || nc.ninja == "" {
		return fmt.Errorf("cmake (%q) and ninja (%q) binaries are required", nc.cmake, nc.ninja)
	}
	if len(spec.BuildTargets) == 0 {
		return fmt.Errorf("cmake build requires non-empty build_targets")
	}
	cmakeSrc := nc.src
	if spec.SourceSubdir != "" {
		if err := validateRelPath("source_subdir", spec.SourceSubdir); err != nil {
			return err
		}
		cmakeSrc = filepath.Join(nc.src, spec.SourceSubdir)
	}

	tokens, err := nc.depTokens()
	if err != nil {
		return err
	}
	tokens["{TIP_RELEASE}"] = nc.release
	if len(spec.PrecompileCObjCandidates) > 0 {
		objPath, err := nc.precompileCObj(spec.PrecompileCIncludeDir, spec.PrecompileCObjCandidates)
		if err != nil {
			return err
		}
		tokens["{PRECOMPILE_OBJ}"] = objPath
	}

	for _, d := range nc.depDirs {
		nc.env = prependPath(nc.env, filepath.Join(d, "bin"))
	}

	useStagingInstall := len(spec.StageInstallBins) > 0 || len(spec.StageInstallDirs) > 0
	useDirectInstall := !useStagingInstall && len(spec.StageBuildBins) == 0 && len(spec.OptionalBuildBins) == 0
	buildDir := filepath.Join(nc.work, "build")
	installPrefix := nc.stage
	if useStagingInstall {
		installPrefix = filepath.Join(nc.work, "install")
	}

	cmakeArgs := []string{
		"-G", "Ninja",
		"-S", cmakeSrc,
		"-B", buildDir,
		"-DCMAKE_MAKE_PROGRAM=" + nc.ninja,
		"-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_C_COMPILER=" + nc.cc,
		"-DCMAKE_CXX_COMPILER=" + nc.cxx,
		"-DCMAKE_AR=" + nc.ar,
	}
	if spec.PassASMCompiler {
		cmakeArgs = append(cmakeArgs, "-DCMAKE_ASM_COMPILER="+nc.cc)
	}
	if useStagingInstall || useDirectInstall {
		cmakeArgs = append(cmakeArgs, "-DCMAKE_INSTALL_PREFIX="+installPrefix)
	}
	if len(nc.depDirs) > 0 {
		cmakeArgs = append(cmakeArgs, "-DCMAKE_PREFIX_PATH="+strings.Join(nc.depDirs, ";"))
	}
	for _, k := range sortedKeys(spec.CMakeDefines) {
		if k == "" || strings.ContainsAny(k, "= \t\n") {
			return fmt.Errorf("invalid cmake_defines key %q", k)
		}
		val, err := expandTokens(spec.CMakeDefines[k], tokens)
		if err != nil {
			return fmt.Errorf("cmake_defines[%s]: %w", k, err)
		}
		cmakeArgs = append(cmakeArgs, fmt.Sprintf("-D%s=%s", k, val))
	}
	for _, define := range sortedKeys(spec.HostToolDefines) {
		rel := spec.HostToolDefines[define]
		if err := validateRelPath("host_tool_defines", rel); err != nil {
			return err
		}
		if nc.hostTool != "" {
			toolPath := filepath.Join(nc.hostTool, rel)
			if fi, err := os.Stat(toolPath); err == nil && !fi.IsDir() {
				cmakeArgs = append(cmakeArgs, fmt.Sprintf("-D%s=%s", define, toolPath))
			}
		}
	}
	if spec.VersionFromCMakePrefix != "" {
		ver, err := extractCMakeVersion(cmakeSrc, spec.VersionFromCMakePrefix, nc.release, nc.rev)
		if err != nil {
			return err
		}
		cmakeArgs = append(cmakeArgs, fmt.Sprintf("-D%s=%s", spec.VersionFromCMakePrefix, ver))
	}
	cmakeArgs = append(cmakeArgs, nc.ccacheFlags...)

	if err := nc.runCmd(nc.work, nil, nc.cmake, cmakeArgs...); err != nil {
		return err
	}
	ninjaArgs := append([]string{"-C", buildDir}, spec.BuildTargets...)
	if err := nc.runCmd(nc.work, nil, nc.ninja, ninjaArgs...); err != nil {
		return err
	}
	return nc.stageCMakeOutputs(spec, buildDir, installPrefix)
}

func (nc *nativeEnv) stageCMakeOutputs(spec *nativeSpec, buildDir, installPrefix string) error {
	if err := stageFileMap(buildDir, nc.stage, spec.StageBuildBins, 0o755, false); err != nil {
		return err
	}
	if err := stageFileMap(buildDir, nc.stage, spec.OptionalBuildBins, 0o755, true); err != nil {
		return err
	}
	if err := stageFileMap(installPrefix, nc.stage, spec.StageInstallBins, 0o755, false); err != nil {
		return err
	}
	for _, srcRel := range sortedKeys(spec.StageInstallDirs) {
		dstRel := spec.StageInstallDirs[srcRel]
		if err := validateRelPath("stage_install_dirs", srcRel); err != nil {
			return err
		}
		if err := validateRelPath("stage_install_dirs", dstRel); err != nil {
			return err
		}
		if err := copyTreePreserveLinks(filepath.Join(installPrefix, srcRel), filepath.Join(nc.stage, dstRel)); err != nil {
			return err
		}
	}
	if err := stageFileMap(nc.src, nc.stage, spec.StageSrcFiles, 0o644, false); err != nil {
		return err
	}
	if len(spec.ExtraDestdirTargets) > 0 || len(spec.ExtraBuildBins) > 0 {
		if nc.extraOut == "" {
			return fmt.Errorf("extra_out is required with extra_destdir_targets or extra_build_bins")
		}
	}
	if len(spec.ExtraDestdirTargets) > 0 {
		destdir := filepath.Join(nc.work, "extra-destdir")
		extraNinja := append([]string{"-C", buildDir}, spec.ExtraDestdirTargets...)
		if err := nc.runCmd(nc.work, []string{"DESTDIR=" + destdir}, nc.ninja, extraNinja...); err != nil {
			return err
		}
		stagedRoot := filepath.Join(destdir, strings.TrimPrefix(nc.stage, "/"))
		entries, err := os.ReadDir(stagedRoot)
		if err != nil {
			return fmt.Errorf("read extra DESTDIR %s: %w", stagedRoot, err)
		}
		for _, e := range entries {
			if err := finishOut(filepath.Join(stagedRoot, e.Name()), filepath.Join(nc.stageExtra, e.Name())); err != nil {
				return err
			}
		}
	}
	if err := stageFileMap(buildDir, nc.stageExtra, spec.ExtraBuildBins, 0o755, false); err != nil {
		return err
	}
	if err := finishOut(nc.stage, nc.out); err != nil {
		return err
	}
	if nc.extraOut != "" {
		return finishOut(nc.stageExtra, nc.extraOut)
	}
	return nil
}

func (nc *nativeEnv) precompileCObj(incRel string, candidates []string) (string, error) {
	if err := validateRelPath("precompile_c_include_dir", incRel); err != nil {
		return "", err
	}
	incDir := filepath.Join(nc.src, incRel)
	objPath := filepath.Join(nc.work, "precompile.o")
	for _, cand := range candidates {
		if err := validateRelPath("precompile_c_obj_candidates", cand); err != nil {
			return "", err
		}
		full := filepath.Join(nc.src, cand)
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
			if err := nc.runCmd(nc.work, nil, nc.cc, "-c", "-O2", "-I", incDir, "-o", objPath, full); err != nil {
				return "", err
			}
			return objPath, nil
		}
	}
	return "", fmt.Errorf("precompile C source not found among %v", candidates)
}

// extractCMakeVersion parses <PREFIX>_MAJOR, <PREFIX>_MINOR, and <PREFIX>_PATCH from CMakeLists.txt
// and stamps it with our canonical d5 release/rev suffix. Fails closed if any part is missing.
func extractCMakeVersion(cmakeSrc, prefix, release, rev string) (string, error) {
	if !identRe.MatchString(prefix) {
		return "", fmt.Errorf("invalid version_from_cmake_prefix %q", prefix)
	}
	if release == "" {
		return "", fmt.Errorf("cannot stamp %s: empty release stamp", prefix)
	}
	if rev == "" {
		return "", fmt.Errorf("cannot stamp %s: empty revision stamp", prefix)
	}
	root, err := os.OpenRoot(cmakeSrc)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := readRootFile(root, "CMakeLists.txt", 4<<20)
	if err != nil {
		return "", fmt.Errorf("read %s/CMakeLists.txt: %w", cmakeSrc, err)
	}
	findPart := func(suffix string) (string, error) {
		re := regexp.MustCompile(`(?m)^set\(` + prefix + `_` + suffix + `\s+([0-9]+)\)`)
		m := re.FindSubmatch(data)
		if m == nil {
			return "", fmt.Errorf("%s/CMakeLists.txt missing set(%s_%s <N>)", cmakeSrc, prefix, suffix)
		}
		return string(m[1]), nil
	}
	major, err := findPart("MAJOR")
	if err != nil {
		return "", err
	}
	minor, err := findPart("MINOR")
	if err != nil {
		return "", err
	}
	patch, err := findPart("PATCH")
	if err != nil {
		return "", err
	}
	shortRev := rev
	if len(shortRev) > 9 {
		shortRev = shortRev[:9]
	}
	return fmt.Sprintf("%s.%s.%s-d5.%s+%s", major, minor, patch, release, shortRev), nil
}
