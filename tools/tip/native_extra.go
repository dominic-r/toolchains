package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	sha40Re             = regexp.MustCompile(`^[0-9a-f]{40}$`)
	bazelWorkspaceFiles = map[string]struct{}{
		"BUILD": {}, "BUILD.bazel": {}, "WORKSPACE": {}, "WORKSPACE.bazel": {}, "MODULE.bazel": {}, "REPO.bazel": {},
	}
)

func renderBootstrapToml(spec *nativeSpec, release, stage string) (string, error) {
	q := func(s string) (string, error) {
		b, err := json.Marshal(s)
		return string(b), err
	}
	qList := func(items []string) (string, error) {
		parts := make([]string, len(items))
		for i, it := range items {
			s, err := q(it)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	}
	profile, err := q(spec.BootstrapProfile)
	if err != nil {
		return "", err
	}
	targets, err := q(strings.Join(spec.LLVMTargets, ";"))
	if err != nil {
		return "", err
	}
	buildTargets, err := qList(spec.RustBuildTargets)
	if err != nil {
		return "", err
	}
	tools, err := qList(spec.RustTools)
	if err != nil {
		return "", err
	}
	desc, err := q(fmt.Sprintf("%s (%s)", spec.DescriptionPrefix, release))
	if err != nil {
		return "", err
	}
	channel, err := q(spec.RustChannel)
	if err != nil {
		return "", err
	}
	prefix, err := q(stage)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{
		"profile = " + profile,
		`change-id = "ignore"`,
		"",
		"[llvm]",
		"download-ci-llvm = false",
		"ninja = true",
		"assertions = false",
		"targets = " + targets,
		`experimental-targets = ""`,
		"",
		"[build]",
		"target = " + buildTargets,
		"extended = true",
		"tools = " + tools,
		"docs = false",
		fmt.Sprintf("cargo-native-static = %t", spec.CargoNativeStatic),
		"description = " + desc,
		"",
		"[rust]",
		"channel = " + channel,
		fmt.Sprintf("debuginfo-level = %d", spec.DebuginfoLevel),
		fmt.Sprintf("lld = %t", spec.RustLLD),
		"",
		"[install]",
		"prefix = " + prefix,
		"",
	}, "\n"), nil
}

func (nc *nativeEnv) runBootstrapToml(spec *nativeSpec) error {
	if !strings.HasPrefix(spec.UpstreamRepo, "https://") {
		return fmt.Errorf("upstream_repo must start with https://, got %q", spec.UpstreamRepo)
	}
	if spec.BootstrapStage < 1 {
		return fmt.Errorf("bootstrap_stage must be >= 1, got %d", spec.BootstrapStage)
	}
	if nc.cmake != "" {
		nc.env = prependPath(nc.env, filepath.Dir(nc.cmake))
	}
	if nc.ninja != "" {
		nc.env = prependPath(nc.env, filepath.Dir(nc.ninja))
	}
	rustSrc := nc.src
	if nc.upstreamSHA != "" {
		if !sha40Re.MatchString(nc.upstreamSHA) {
			return fmt.Errorf("invalid upstream SHA %q", nc.upstreamSHA)
		}
		rustSrc = filepath.Join(nc.work, "rust-src")
		if err := os.MkdirAll(rustSrc, 0o755); err != nil {
			return err
		}
		safeGit := []string{
			"-c", "core.hooksPath=/dev/null",
			"-c", "core.fsmonitor=false",
			"-c", "protocol.allow=never",
			"-c", "protocol.https.allow=always",
		}
		gitSteps := [][]string{
			{"init", "-q"},
			{"remote", "add", "origin", spec.UpstreamRepo},
			{"fetch", "--depth=1", "origin", nc.upstreamSHA},
			{"checkout", "--detach", "-q", "FETCH_HEAD"},
			{"submodule", "update", "--init", "--recursive", "--depth=1"},
		}
		for _, step := range gitSteps {
			if err := nc.runCmd(rustSrc, nil, "git", slices.Concat(safeGit, step)...); err != nil {
				return err
			}
		}
	}
	tomlText, err := renderBootstrapToml(spec, nc.release, nc.stage)
	if err != nil {
		return err
	}
	tomlPath := filepath.Join(nc.work, "bootstrap.toml")
	if err := os.WriteFile(tomlPath, []byte(tomlText), 0o644); err != nil {
		return err
	}
	if err := nc.runCmd(nc.work, nil, "python3", filepath.Join(rustSrc, "x.py"), "install", "--config", tomlPath, "--stage", fmt.Sprintf("%d", spec.BootstrapStage)); err != nil {
		return err
	}
	return finishOut(nc.stage, nc.out)
}

func (nc *nativeEnv) runNestedBazel(spec *nativeSpec) error {
	if !strings.HasPrefix(spec.BazelTarget, "//") {
		return fmt.Errorf("bazel_target must start with '//', got %q", spec.BazelTarget)
	}
	if nc.bootJDK != "" {
		cleanJDK := filepath.Join(nc.work, "clean-jdk")
		if err := os.MkdirAll(cleanJDK, 0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(nc.bootJDK)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if _, skip := bazelWorkspaceFiles[e.Name()]; skip {
				continue
			}
			if err := os.Symlink(filepath.Join(nc.bootJDK, e.Name()), filepath.Join(cleanJDK, e.Name())); err != nil {
				return err
			}
		}
		nc.env = withEnvOverride(nc.env, "JAVA_HOME", cleanJDK)
		nc.env = prependPath(nc.env, filepath.Join(cleanJDK, "bin"))
	}

	workSrc := filepath.Join(nc.work, "src")
	archivePath := filepath.Join(nc.src, "upstream.tar.gz")
	if fi, err := os.Stat(archivePath); err == nil && !fi.IsDir() {
		if err := os.MkdirAll(workSrc, 0o755); err != nil {
			return err
		}
		if err := nc.runCmd(nc.work, nil, "tar", "-xzf", archivePath, "--strip-components=1", "-C", workSrc); err != nil {
			return err
		}
	} else {
		var serr error
		if workSrc, serr = nc.stageSrc(); serr != nil {
			return serr
		}
	}

	bazelBin := resolveTool("", "bazel")
	if bazelBin == "" {
		return fmt.Errorf("bazel executable not found in PATH")
	}
	startup := []string{
		"--nosystem_rc",
		"--nohome_rc",
		"--host_jvm_args=-Djava.net.preferIPv4Stack=true",
		"--output_base=" + filepath.Join(nc.work, "bazel-out"),
	}
	defer func() {
		_ = nc.runCmd(workSrc, nil, bazelBin, append(append([]string(nil), startup...), "shutdown")...)
	}()

	buildArgs := append(append([]string(nil), startup...), "build")
	if nc.cacheDir != "" {
		repoCache := filepath.Join(nc.cacheDir, "bazel-repo-cache")
		if err := os.MkdirAll(repoCache, 0o755); err != nil {
			return err
		}
		buildArgs = append(buildArgs, "--repository_cache="+repoCache)
	}
	buildArgs = append(buildArgs, spec.BazelTarget)
	if err := nc.runCmd(workSrc, nil, bazelBin, buildArgs...); err != nil {
		return err
	}
	if err := stageFileMap(filepath.Join(workSrc, "bazel-bin"), nc.stage, spec.StageBazelFiles, 0o644, false); err != nil {
		return err
	}
	if err := stageFileMap(workSrc, nc.stage, spec.StageSrcFiles, 0o644, false); err != nil {
		return err
	}
	return finishOut(nc.stage, nc.out)
}
