package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

func buildCopybara(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	if o.bootJDKDir != "" {
		cleanJDK, err := stageCleanJDKHome(o.bootJDKDir, filepath.Join(workDir, "clean-jdk"))
		if err != nil {
			return err
		}
		env = withEnvOverride(env, "JAVA_HOME", cleanJDK)
		env = prependPath(env, filepath.Join(cleanJDK, "bin"))
	}
	srcCopy := filepath.Join(workDir, "src")
	stageDir := filepath.Join(workDir, "stage")
	outBase := filepath.Join(workDir, "bazel-out")
	archive := filepath.Join(o.srcDir, "upstream.tar.gz")
	if _, err := os.Stat(archive); err == nil {
		if err := os.MkdirAll(srcCopy, 0o755); err != nil {
			return err
		}
		if err := runTool(workDir, env, "tar", "-xzf", archive, "--strip-components=1", "-C", srcCopy); err != nil {
			return err
		}
	} else if err := copyDirTree(o.srcDir, srcCopy); err != nil {
		return err
	}
	bazelBin, err := exec.LookPath("bazel")
	if err != nil {
		return fmt.Errorf("copybara requires bazel on PATH: %w", err)
	}
	startupArgs := []string{
		"--nosystem_rc",
		"--nohome_rc",
		"--host_jvm_args=-Djava.net.preferIPv4Stack=true",
		"--output_base=" + outBase,
	}
	defer func() {
		shutdownArgs := append(append([]string(nil), startupArgs...), "shutdown")
		_ = runTool(srcCopy, env, bazelBin, shutdownArgs...)
	}()
	buildArgs := append(append([]string(nil), startupArgs...), "build")
	if o.nativeCache != "" {
		repoCache := filepath.Join(o.nativeCache, "bazel-repo-cache")
		_ = os.MkdirAll(repoCache, 0o755)
		buildArgs = append(buildArgs, "--repository_cache="+repoCache)
	}
	buildArgs = append(buildArgs, "//java/com/google/copybara:copybara_deploy.jar")
	if err := runTool(srcCopy, env, bazelBin, buildArgs...); err != nil {
		return err
	}
	jar := filepath.Join(srcCopy, "bazel-bin", "java", "com", "google", "copybara", "copybara_deploy.jar")
	if err := copyExecFile(jar, filepath.Join(stageDir, "lib", "copybara_deploy.jar"), 0o644); err != nil {
		return err
	}
	if err := copyExecFile(filepath.Join(srcCopy, "LICENSE"), filepath.Join(stageDir, "LICENSE"), 0o644); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func buildJDK(o nativeOpts, workDir string) error {
	env, _ := baseBuildEnv(workDir, o.nativeCache)
	srcCopy := filepath.Join(workDir, "src")
	if err := copyDirTree(o.srcDir, srcCopy); err != nil {
		return err
	}
	jobs := strconv.Itoa(max(runtime.NumCPU(), 1))
	cfgArgs := []string{
		"configure",
		"--with-jvm-variants=server",
		"--with-vendor-name=d5-internal",
		"--with-vendor-url=https://d5c.dev",
		"--with-version-opt=d5-" + o.release,
		"--with-num-cores=" + jobs,
		"--disable-warnings-as-errors",
	}
	if o.bootJDKDir != "" {
		cfgArgs = append(cfgArgs, "--with-boot-jdk="+o.bootJDKDir)
	}
	if err := runTool(srcCopy, env, "bash", cfgArgs...); err != nil {
		return err
	}
	if err := runTool(srcCopy, env, "make", "images", "JOBS="+jobs); err != nil {
		return err
	}
	matches, err := filepath.Glob(filepath.Join(srcCopy, "build", "linux-x86_64-server-release", "images", "jdk"))
	if err != nil || len(matches) == 0 {
		return fmt.Errorf("jdk build did not produce images/jdk (err=%v)", err)
	}
	return replaceDir(matches[0], o.outDir)
}

func withEnvOverride(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if len(kv) >= len(prefix) && kv[:len(prefix)] == prefix {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+val)
}

func prependPath(env []string, dir string) []string {
	for i, kv := range env {
		if len(kv) >= 5 && kv[:5] == "PATH=" {
			out := append([]string(nil), env...)
			out[i] = "PATH=" + dir + string(os.PathListSeparator) + kv[5:]
			return out
		}
	}
	return append(env, "PATH="+dir)
}

// stageCleanJDKHome creates a symlink view of a Bazel-fetched JDK directory without Bazel
// root files (BUILD.bazel, WORKSPACE, MODULE.bazel) so nested Bazel local_java_repository
// does not collide when symlinking JAVA_HOME entries.
func stageCleanJDKHome(srcDir, dstDir string) (string, error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		switch e.Name() {
		case "BUILD", "BUILD.bazel", "WORKSPACE", "WORKSPACE.bazel", "MODULE.bazel", "REPO.bazel":
			continue
		}
		if err := os.Symlink(filepath.Join(srcDir, e.Name()), filepath.Join(dstDir, e.Name())); err != nil {
			return "", err
		}
	}
	return dstDir, nil
}
