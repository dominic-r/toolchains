package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// nativeSpec is the declarative JSON build specification produced by Bazel rules.
// Every driver is strictly build-system generic with zero per-tool hardcoded recipes.
type nativeSpec struct {
	Mode string `json:"mode"`

	// Shared environment controls.
	UseToolchainCC bool              `json:"use_toolchain_cc,omitempty"`
	Env            map[string]string `json:"env,omitempty"`

	// Make driver fields.
	PrefixVar        string            `json:"prefix_var,omitempty"`
	PreMakeTargets   []string          `json:"pre_make_targets,omitempty"`
	KconfigOverrides map[string]string `json:"kconfig_overrides,omitempty"`
	MakeVars         map[string]string `json:"make_vars,omitempty"`
	MakeTargets      []string          `json:"make_targets,omitempty"`
	Rpaths           []string          `json:"rpaths,omitempty"`
	EnableRustVar    string            `json:"enable_rust_var,omitempty"`

	// Meson + Ninja driver fields.
	MesonOptions map[string]string `json:"meson_options,omitempty"`

	// CMake + Ninja driver fields.
	SourceSubdir             string            `json:"source_subdir,omitempty"`
	PassASMCompiler          bool              `json:"pass_asm_compiler,omitempty"`
	CMakeDefines             map[string]string `json:"cmake_defines,omitempty"`
	BuildTargets             []string          `json:"build_targets,omitempty"`
	PrecompileCObjCandidates []string          `json:"precompile_c_obj_candidates,omitempty"`
	PrecompileCIncludeDir    string            `json:"precompile_c_include_dir,omitempty"`
	HostToolDefines          map[string]string `json:"host_tool_defines,omitempty"`
	VersionFromCMakePrefix   string            `json:"version_from_cmake_prefix,omitempty"`
	StageBuildBins           map[string]string `json:"stage_build_bins,omitempty"`
	OptionalBuildBins        map[string]string `json:"optional_build_bins,omitempty"`
	StageInstallBins         map[string]string `json:"stage_install_bins,omitempty"`
	StageInstallDirs         map[string]string `json:"stage_install_dirs,omitempty"`
	StageSrcFiles            map[string]string `json:"stage_src_files,omitempty"`
	ExtraDestdirTargets      []string          `json:"extra_destdir_targets,omitempty"`
	ExtraBuildBins           map[string]string `json:"extra_build_bins,omitempty"`

	// Configure + Make driver fields.
	RunAutogen           bool              `json:"run_autogen,omitempty"`
	ConfigureCmd         []string          `json:"configure_cmd,omitempty"`
	PrefixFlag           string            `json:"prefix_flag,omitempty"`
	ConfigureFlags       []string          `json:"configure_flags,omitempty"`
	BootJDKFlag          string            `json:"boot_jdk_flag,omitempty"`
	MakeJobsVar          string            `json:"make_jobs_var,omitempty"`
	InstallTargets         []string          `json:"install_targets,omitempty"`
	PostInstallMakeVars    map[string]string `json:"post_install_make_vars,omitempty"`
	PostInstallMakeTargets []string          `json:"post_install_make_targets,omitempty"`
	InstallBins            map[string]string `json:"install_bins,omitempty"`
	StageDepFiles        map[string]string `json:"stage_dep_files,omitempty"`
	OpenSSLFIPSInstall   bool              `json:"openssl_fips_install,omitempty"`
	OutputSubdir         string            `json:"output_subdir,omitempty"`
	BinSymlinks          map[string]string `json:"bin_symlinks,omitempty"`
	RewriteShebangPrefix string            `json:"rewrite_shebang_prefix,omitempty"`
	RewriteShebangTo     string            `json:"rewrite_shebang_to,omitempty"`
	StripDirs            []string          `json:"strip_dirs,omitempty"`
	PruneDirNames        []string          `json:"prune_dir_names,omitempty"`
	NodeWrappers         bool              `json:"node_wrappers,omitempty"`

	// Bootstrap TOML driver fields.
	UpstreamRepo      string   `json:"upstream_repo,omitempty"`
	BootstrapStage    int      `json:"bootstrap_stage,omitempty"`
	BootstrapProfile  string   `json:"bootstrap_profile,omitempty"`
	LLVMTargets       []string `json:"llvm_targets,omitempty"`
	RustBuildTargets  []string `json:"rust_build_targets,omitempty"`
	RustTools         []string `json:"rust_tools,omitempty"`
	RustChannel       string   `json:"rust_channel,omitempty"`
	DescriptionPrefix string   `json:"description_prefix,omitempty"`
	DebuginfoLevel    int      `json:"debuginfo_level,omitempty"`
	RustLLD           bool     `json:"rust_lld,omitempty"`
	CargoNativeStatic bool     `json:"cargo_native_static,omitempty"`

	// Nested Bazel driver fields.
	BazelTarget     string            `json:"bazel_target,omitempty"`
	StageBazelFiles map[string]string `json:"stage_bazel_files,omitempty"`
}

type nativeEnv struct {
	src, out, extraOut, postInstallSrc string
	cmake, ninja, meson, cc, cxx, ar string
	release, rev, upstreamSHA        string
	hostTool, bootJDK                  string
	depDirs, toolBins, toolDirs        []string
	rustRoot, cacheDir               string
	work, stage, stageExtra          string
	jobs                             string
	env, ccacheFlags                 []string
}

type multiStringFlag []string

func (m *multiStringFlag) String() string { return strings.Join(*m, ",") }

func (m *multiStringFlag) Set(v string) error {
	if v != "" {
		*m = append(*m, v)
	}
	return nil
}

func runNativeBuild(args []string) int {
	fl := flag.NewFlagSet("native-build", flag.ContinueOnError)
	specFile := fl.String("spec", "", "path to JSON native build spec")
	src := fl.String("src", "", "upstream source root directory")
	out := fl.String("out", "", "primary output directory")
	extraOut := fl.String("extra-out", "", "optional secondary output directory")
	postInstallSrc := fl.String("post-install-src", "", "optional post-install extension source directory")
	cmakeBin := fl.String("cmake", "", "cmake executable path")
	ninjaBin := fl.String("ninja", "", "ninja executable path")
	mesonPy := fl.String("meson", "", "optional meson.py entry point path")
	ccBin := fl.String("cc", "", "C compiler executable path")
	cxxBin := fl.String("cxx", "", "C++ compiler executable path")
	arBin := fl.String("ar", "", "archiver executable path")
	release := fl.String("release", "", "release stamp")
	rev := fl.String("rev", "", "monorepo revision stamp")
	upstreamSHA := fl.String("upstream-sha", "", "optional 40-char upstream commit SHA")
	hostTool := fl.String("host-tool", "", "optional host tool directory")
	var depDirs, toolBins, toolDirs multiStringFlag
	fl.Var(&depDirs, "dep-dir", "optional dependency prefix directory (repeatable)")
	fl.Var(&toolBins, "tool-bin", "optional host tool executable path (repeatable)")
	fl.Var(&toolDirs, "tool-dir", "optional named tool data dir 'name=path' (repeatable)")
	bootJDK := fl.String("boot-jdk", "", "optional bootstrap JDK directory")
	rustRoot := fl.String("rust-root", "", "optional self-hosted Rust sysroot")
	cacheDir := fl.String("cache-dir", "", "optional native cache directory")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if *specFile == "" || *src == "" || *out == "" || *ccBin == "" || *cxxBin == "" || *arBin == "" {
		usage()
	}
	spec, err := readNativeSpec(*specFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tip native-build:", err)
		return 1
	}
	nc, err := newNativeEnv(
		*src, *out, *extraOut, *postInstallSrc, *cmakeBin, *ninjaBin, *mesonPy, *ccBin, *cxxBin, *arBin,
		*release, *rev, *upstreamSHA, *hostTool, depDirs, toolBins, toolDirs, *bootJDK, *rustRoot, *cacheDir,
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tip native-build:", err)
		return 1
	}
	defer nc.close()
	if err := nc.execute(spec); err != nil {
		fmt.Fprintln(os.Stderr, "tip native-build:", err)
		return 1
	}
	return 0
}

func readNativeSpec(path string) (*nativeSpec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var spec nativeSpec
	if err := dec.Decode(&spec); err != nil {
		return nil, fmt.Errorf("parse spec %s: %w", path, err)
	}
	if spec.Mode == "" {
		return nil, fmt.Errorf("spec %s: mode is required", path)
	}
	return &spec, nil
}

func newNativeEnv(
	src, out, extraOut, postInstallSrc, cmakeBin, ninjaBin, mesonPy, ccBin, cxxBin, arBin,
	release, rev, upstreamSHA, hostTool string, depDirs, toolBins, toolDirs []string, bootJDK, rustRoot, cacheDir string,
) (*nativeEnv, error) {
	absOpt := func(p string) (string, error) {
		if p == "" {
			return "", nil
		}
		return filepath.Abs(p)
	}
	nc := &nativeEnv{
		release:     release,
		rev:         rev,
		upstreamSHA: upstreamSHA,
		jobs:        strconv.Itoa(max(runtime.NumCPU(), 1)),
		cmake:       resolveTool(cmakeBin, "cmake"),
		ninja:       resolveTool(ninjaBin, "ninja"),
	}
	var err error
	if nc.cc, err = resolveCC(ccBin); err != nil {
		return nil, err
	}
	for _, pair := range []struct {
		dst *string
		raw string
	}{
		{&nc.src, src}, {&nc.out, out}, {&nc.extraOut, extraOut}, {&nc.postInstallSrc, postInstallSrc},
		{&nc.meson, mesonPy}, {&nc.cxx, cxxBin}, {&nc.ar, arBin}, {&nc.hostTool, hostTool},
		{&nc.bootJDK, bootJDK}, {&nc.rustRoot, rustRoot},
		{&nc.cacheDir, cacheDir},
	} {
		if *pair.dst, err = absOpt(pair.raw); err != nil {
			return nil, err
		}
	}
	for _, d := range depDirs {
		if abs, aerr := absOpt(d); aerr != nil {
			return nil, aerr
		} else if abs != "" {
			nc.depDirs = append(nc.depDirs, abs)
		}
	}
	for _, tb := range toolBins {
		if abs, aerr := absOpt(tb); aerr != nil {
			return nil, aerr
		} else if abs != "" {
			nc.toolBins = append(nc.toolBins, abs)
		}
	}
	for _, td := range toolDirs {
		name, p, ok := strings.Cut(td, "=")
		if !ok || name == "" || p == "" {
			return nil, fmt.Errorf("invalid --tool-dir %q", td)
		}
		abs, aerr := filepath.Abs(p)
		if aerr != nil {
			return nil, aerr
		}
		nc.toolDirs = append(nc.toolDirs, name+"="+abs)
	}
	if nc.work, err = os.MkdirTemp("", "d5-native-"); err != nil {
		return nil, err
	}
	nc.stage = filepath.Join(nc.work, "stage")
	nc.stageExtra = filepath.Join(nc.work, "stage-extra")
	if err := os.MkdirAll(nc.stage, 0o755); err != nil {
		nc.close()
		return nil, err
	}
	if err := os.MkdirAll(nc.stageExtra, 0o755); err != nil {
		nc.close()
		return nil, err
	}
	if err := nc.initEnv(); err != nil {
		nc.close()
		return nil, err
	}
	return nc, nil
}

func (nc *nativeEnv) close() {
	if nc.work != "" {
		_ = os.RemoveAll(nc.work)
	}
}

func resolveCC(ccPath string) (string, error) {
	abs, err := filepath.Abs(ccPath)
	if err != nil {
		return "", err
	}
	if filepath.Base(abs) == "c++" {
		sibling := filepath.Join(filepath.Dir(abs), "cc")
		if fi, serr := os.Stat(sibling); serr == nil && !fi.IsDir() {
			return sibling, nil
		}
	}
	return abs, nil
}

func resolveTool(path, fallback string) string {
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			if abs, aerr := filepath.Abs(path); aerr == nil {
				return abs
			}
		}
	}
	if p, err := exec.LookPath(fallback); err == nil {
		return p
	}
	return ""
}

func (nc *nativeEnv) initEnv() error {
	env := os.Environ()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	zigCache := filepath.Join(nc.work, "zig-cache")
	env = withEnvOverride(env, "EXT_BUILD_ROOT", cwd)
	env = withEnvOverride(env, "ZIG_GLOBAL_CACHE_DIR", zigCache)
	env = withEnvOverride(env, "ZIG_LOCAL_CACHE_DIR", zigCache)
	if os.Getenv("HOME") == "" {
		home := filepath.Join(nc.work, "home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			return err
		}
		env = withEnvOverride(env, "HOME", home)
	}
	if os.Getenv("USER") == "" {
		env = withEnvOverride(env, "USER", "root")
	}
	cacheRoot := nc.work
	if nc.cacheDir != "" {
		cacheRoot = nc.cacheDir
	}
	for _, item := range []struct{ key, sub string }{
		{"XDG_CACHE_HOME", "xdg-cache"},
		{"BAZELISK_HOME", "bazelisk"},
	} {
		if os.Getenv(item.key) == "" {
			p := filepath.Join(cacheRoot, item.sub)
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			env = withEnvOverride(env, item.key, p)
		}
	}
	if nc.cacheDir != "" {
		if _, err := exec.LookPath("ccache"); err == nil {
			ccacheDir := filepath.Join(nc.cacheDir, "ccache")
			if err := os.MkdirAll(ccacheDir, 0o755); err != nil {
				return err
			}
			env = withEnvOverride(env, "CCACHE_DIR", ccacheDir)
			env = withEnvOverride(env, "CCACHE_NOHASHDIR", "1")
			env = withEnvOverride(env, "CCACHE_SLOPPINESS", "time_macros,include_file_mtime,include_file_ctime")
			nc.ccacheFlags = []string{
				"-DCMAKE_C_COMPILER_LAUNCHER=ccache",
				"-DCMAKE_CXX_COMPILER_LAUNCHER=ccache",
			}
		}
	}
	if nc.rustRoot != "" {
		rustBin := filepath.Join(nc.rustRoot, "bin")
		rustLib := filepath.Join(nc.rustRoot, "lib")
		env = prependPath(env, rustBin)
		env = withEnvOverride(env, "CARGO", filepath.Join(rustBin, "cargo"))
		env = withEnvOverride(env, "RUSTC", filepath.Join(rustBin, "rustc"))
		if prev := os.Getenv("LD_LIBRARY_PATH"); prev != "" {
			env = withEnvOverride(env, "LD_LIBRARY_PATH", rustLib+string(os.PathListSeparator)+prev)
		} else {
			env = withEnvOverride(env, "LD_LIBRARY_PATH", rustLib)
		}
	}
	nc.env = env
	return nil
}

func (nc *nativeEnv) execute(spec *nativeSpec) error {
	switch spec.Mode {
	case "make":
		return nc.runMake(spec)
	case "cmake":
		return nc.runCMake(spec)
	case "meson":
		return nc.runMeson(spec)
	case "configure_make":
		return nc.runConfigureMake(spec)
	case "bootstrap_toml":
		return nc.runBootstrapToml(spec)
	case "nested_bazel":
		return nc.runNestedBazel(spec)
	default:
		return fmt.Errorf("unsupported native build mode %q", spec.Mode)
	}
}

func (nc *nativeEnv) depTokens() (map[string]string, error) {
	tokens := make(map[string]string, len(nc.depDirs)+len(nc.toolBins))
	for _, d := range nc.depDirs {
		key := "{DEP:" + filepath.Base(d) + "}"
		if prev, dup := tokens[key]; dup {
			return nil, fmt.Errorf("duplicate dep_dirs basename %q (%s and %s)", filepath.Base(d), prev, d)
		}
		tokens[key] = d
	}
	for _, tb := range nc.toolBins {
		key := "{TOOL:" + filepath.Base(tb) + "}"
		if prev, dup := tokens[key]; dup {
			return nil, fmt.Errorf("duplicate tool_bins basename %q (%s and %s)", filepath.Base(tb), prev, tb)
		}
		tokens[key] = tb
	}
	for _, td := range nc.toolDirs {
		name, abs, _ := strings.Cut(td, "=")
		tokens["{TOOL_DIR:"+name+"}"] = abs
	}
	return tokens, nil
}

func (nc *nativeEnv) applyBuildEnv(spec *nativeSpec, tokens map[string]string, includeDepFlags bool) error {
	env := append([]string(nil), nc.env...)
	for _, tb := range nc.toolBins {
		env = prependPath(env, filepath.Dir(tb))
	}
	if includeDepFlags && len(nc.depDirs) > 0 {
		var cppFlags, ldFlags, pkgConfig []string
		for _, d := range nc.depDirs {
			if fi, err := os.Stat(filepath.Join(d, "bin")); err == nil && fi.IsDir() {
				env = prependPath(env, filepath.Join(d, "bin"))
			}
			if fi, err := os.Stat(filepath.Join(d, "include")); err == nil && fi.IsDir() {
				cppFlags = append(cppFlags, "-I"+filepath.Join(d, "include"))
			}
			for _, sub := range []string{"lib", "lib64"} {
				libDir := filepath.Join(d, sub)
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
	if spec.UseToolchainCC {
		env = withEnvOverride(env, "CC", nc.cc)
		env = withEnvOverride(env, "CXX", nc.cxx)
		env = withEnvOverride(env, "AR", nc.ar)
		ranlib := filepath.Join(filepath.Dir(nc.ar), "ranlib")
		if fi, err := os.Stat(ranlib); err == nil && !fi.IsDir() {
			env = withEnvOverride(env, "RANLIB", ranlib)
		}
	}
	for _, k := range sortedKeys(spec.Env) {
		if !identRe.MatchString(k) {
			return fmt.Errorf("invalid env key %q", k)
		}
		val, err := expandTokens(spec.Env[k], tokens)
		if err != nil {
			return fmt.Errorf("env[%s]: %w", k, err)
		}
		env = withEnvOverride(env, k, val)
	}
	nc.env = env
	return nil
}

func (nc *nativeEnv) runCmd(dir string, extraEnv []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	env := nc.env
	if len(extraEnv) > 0 {
		env = append(append([]string(nil), nc.env...), extraEnv...)
	}
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}
