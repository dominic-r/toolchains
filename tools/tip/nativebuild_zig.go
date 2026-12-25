package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var zigVerRE = regexp.MustCompile(`(?m)^set\(ZIG_VERSION_(MAJOR|MINOR|PATCH)\s+([0-9]+)\)`)

func parseZigVersion(cmakeLists, rev string) string {
	vals := map[string]string{"MAJOR": "0", "MINOR": "18", "PATCH": "0"}
	for _, m := range zigVerRE.FindAllStringSubmatch(cmakeLists, -1) {
		vals[m[1]] = m[2]
	}
	short := rev
	if len(short) > 9 {
		short = short[:9]
	}
	if short == "" {
		short = "dev"
	}
	return fmt.Sprintf("%s.%s.%s-d5+%s", vals["MAJOR"], vals["MINOR"], vals["PATCH"], short)
}

func buildZigLLVM(o nativeOpts, workDir, hostPrefix, llvmBuild string, env, ccache []string, extraTargets ...string) error {
	llvmArgs := append([]string{
		"-G", "Ninja",
		"-S", filepath.Join(o.extraSrcDir, "llvm"),
		"-B", llvmBuild,
		"-DCMAKE_MAKE_PROGRAM=" + o.ninjaBin,
		"-DCMAKE_INSTALL_PREFIX=" + hostPrefix,
		"-DCMAKE_PREFIX_PATH=" + hostPrefix,
		"-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_C_COMPILER=" + o.ccBin,
		"-DCMAKE_CXX_COMPILER=" + o.cxxBin,
		"-DCMAKE_ASM_COMPILER=" + o.ccBin,
		"-DCMAKE_AR=" + o.arBin,
		"-DLLVM_ENABLE_PROJECTS=lld;clang",
		"-DLLVM_BUILD_TOOLS=OFF",
		"-DLLVM_ENABLE_ASSERTIONS=OFF",
		"-DLLVM_ENABLE_BINDINGS=OFF",
		"-DLLVM_ENABLE_LIBEDIT=OFF",
		"-DLLVM_ENABLE_LIBPFM=OFF",
		"-DLLVM_ENABLE_LIBXML2=OFF",
		"-DLLVM_ENABLE_OCAMLDOC=OFF",
		"-DLLVM_ENABLE_PLUGINS=OFF",
		"-DLLVM_ENABLE_TERMINFO=OFF",
		"-DLLVM_ENABLE_Z3_SOLVER=OFF",
		"-DLLVM_ENABLE_ZLIB=OFF",
		"-DLLVM_ENABLE_ZSTD=OFF",
		"-DLLVM_INCLUDE_UTILS=OFF",
		"-DLLVM_INCLUDE_TESTS=OFF",
		"-DLLVM_INCLUDE_EXAMPLES=OFF",
		"-DLLVM_INCLUDE_BENCHMARKS=OFF",
		"-DLLVM_INCLUDE_DOCS=OFF",
		"-DCLANG_BUILD_TOOLS=OFF",
		"-DCLANG_ENABLE_OBJC_REWRITER=ON",
		"-DCLANG_INCLUDE_DOCS=OFF",
		"-DCLANG_INCLUDE_TESTS=OFF",
		"-DLLD_BUILD_TOOLS=OFF",
	}, ccache...)
	if err := runTool(workDir, env, o.cmakeBin, llvmArgs...); err != nil {
		return err
	}
	ninjaArgs := append([]string{"-C", llvmBuild, "install", "llvm-config"}, extraTargets...)
	if err := runTool(workDir, env, o.ninjaBin, ninjaArgs...); err != nil {
		return err
	}
	return copyExecFile(filepath.Join(llvmBuild, "bin", "llvm-config"), filepath.Join(hostPrefix, "bin", "llvm-config"), 0o755)
}

func buildZigCMake(o nativeOpts, workDir, hostPrefix, zigBuild, zigVer string, env, ccache []string) error {
	zigArgs := append([]string{
		"-G", "Ninja",
		"-S", o.srcDir,
		"-B", zigBuild,
		"-DCMAKE_MAKE_PROGRAM=" + o.ninjaBin,
		"-DCMAKE_INSTALL_PREFIX=" + hostPrefix,
		"-DCMAKE_PREFIX_PATH=" + hostPrefix,
		"-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_C_COMPILER=" + o.ccBin,
		"-DCMAKE_CXX_COMPILER=" + o.cxxBin,
		"-DCMAKE_AR=" + o.arBin,
		"-DZIG_STATIC_LLVM=ON",
		"-DZIG_USE_LLVM_CONFIG=ON",
		"-DZIG_TARGET_TRIPLE=x86_64-linux-gnu.2.41",
		"-DZIG_TARGET_MCPU=baseline",
		"-DZIG_EXTRA_BUILD_ARGS=-Duse-zig-libcxx",
		"-DZIG_VERSION=" + zigVer,
	}, ccache...)
	if err := runTool(workDir, env, o.cmakeBin, zigArgs...); err != nil {
		return err
	}
	return runTool(workDir, env, o.ninjaBin, "-C", zigBuild, "install")
}

func buildZigHost(o nativeOpts, workDir string) error {
	env, ccache := baseBuildEnv(workDir, o.nativeCache)
	rawCMake, err := os.ReadFile(filepath.Join(o.srcDir, "CMakeLists.txt"))
	if err != nil {
		return err
	}
	zigVer := parseZigVersion(string(rawCMake), o.buildRev)
	hostPrefix := filepath.Join(workDir, "host")
	llvmBuild := filepath.Join(workDir, "build-llvm-host")
	if err := buildZigLLVM(o, workDir, hostPrefix, llvmBuild, env, ccache, "clang-tblgen"); err != nil {
		return err
	}
	if err := buildZigCMake(o, workDir, hostPrefix, filepath.Join(workDir, "build-zig-host"), zigVer, env, ccache); err != nil {
		return err
	}
	_ = os.RemoveAll(o.outDir)
	for _, bin := range []string{"zig", "llvm-tblgen", "llvm-ar", "llvm-ranlib", "llvm-rc"} {
		if err := copyExecFile(filepath.Join(hostPrefix, "bin", bin), filepath.Join(o.outDir, "bin", bin), 0o755); err != nil {
			return err
		}
	}
	if err := copyExecFile(filepath.Join(llvmBuild, "bin", "clang-tblgen"), filepath.Join(o.outDir, "bin", "clang-tblgen"), 0o755); err != nil {
		return err
	}
	if err := copyDirTree(filepath.Join(hostPrefix, "lib", "zig"), filepath.Join(o.outDir, "lib", "zig")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(o.outDir, "VERSION"), []byte(zigVer+"\n"), 0o644)
}

func buildZig(o nativeOpts, workDir string) error {
	if o.hostToolDir != "" {
		return buildZigCross(o, workDir)
	}
	env, ccache := baseBuildEnv(workDir, o.nativeCache)
	rawCMake, err := os.ReadFile(filepath.Join(o.srcDir, "CMakeLists.txt"))
	if err != nil {
		return err
	}
	zigVer := parseZigVersion(string(rawCMake), o.buildRev)
	hostPrefix := filepath.Join(workDir, "host")
	if err := buildZigLLVM(o, workDir, hostPrefix, filepath.Join(workDir, "build-llvm-host"), env, ccache); err != nil {
		return err
	}
	if err := buildZigCMake(o, workDir, hostPrefix, filepath.Join(workDir, "build-zig"), zigVer, env, ccache); err != nil {
		return err
	}
	stageDir := filepath.Join(workDir, "stage")
	if err := copyExecFile(filepath.Join(hostPrefix, "bin", "zig"), filepath.Join(stageDir, "zig"), 0o755); err != nil {
		return err
	}
	if err := copyDirTree(filepath.Join(hostPrefix, "lib", "zig"), filepath.Join(stageDir, "lib")); err != nil {
		return err
	}
	if err := copyExecFile(filepath.Join(o.srcDir, "LICENSE"), filepath.Join(stageDir, "LICENSE"), 0o644); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}

func buildZigCross(o nativeOpts, workDir string) error {
	env, ccache := baseBuildEnv(workDir, o.nativeCache)
	hostZig := filepath.Join(o.hostToolDir, "bin", "zig")
	verRaw, err := os.ReadFile(filepath.Join(o.hostToolDir, "VERSION"))
	if err != nil {
		return err
	}
	zigVer := strings.TrimSpace(string(verRaw))
	targetTriple := "x86_64-linux-gnu.2.41"
	targetLLVM := filepath.Join(workDir, "target-llvm")
	llvmBuild := filepath.Join(workDir, "build-llvm-target")
	llvmArgs := append([]string{
		"-G", "Ninja",
		"-S", filepath.Join(o.extraSrcDir, "llvm"),
		"-B", llvmBuild,
		"-DCMAKE_MAKE_PROGRAM=" + o.ninjaBin,
		"-DCMAKE_INSTALL_PREFIX=" + targetLLVM,
		"-DCMAKE_PREFIX_PATH=" + targetLLVM,
		"-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_CROSSCOMPILING=ON",
		"-DCMAKE_SYSTEM_NAME=Linux",
		"-DCMAKE_SYSTEM_PROCESSOR=x86_64",
		"-DCMAKE_C_COMPILER=" + hostZig + ";cc;-fno-sanitize=all;-s;-target;" + targetTriple + ";-mcpu=baseline",
		"-DCMAKE_CXX_COMPILER=" + hostZig + ";c++;-fno-sanitize=all;-s;-target;" + targetTriple + ";-mcpu=baseline",
		"-DCMAKE_ASM_COMPILER=" + hostZig + ";cc;-fno-sanitize=all;-s;-target;" + targetTriple + ";-mcpu=baseline",
		"-DCMAKE_LINK_DEPENDS_USE_LINKER=OFF",
		"-DCMAKE_RC_COMPILER=" + filepath.Join(o.hostToolDir, "bin", "llvm-rc"),
		"-DCMAKE_AR=" + filepath.Join(o.hostToolDir, "bin", "llvm-ar"),
		"-DCMAKE_RANLIB=" + filepath.Join(o.hostToolDir, "bin", "llvm-ranlib"),
		"-DLLVM_TABLEGEN=" + filepath.Join(o.hostToolDir, "bin", "llvm-tblgen"),
		"-DCLANG_TABLEGEN=" + filepath.Join(o.hostToolDir, "bin", "clang-tblgen"),
		"-DLLVM_ENABLE_PROJECTS=lld;clang",
		"-DLLVM_BUILD_STATIC=ON",
		"-DLLVM_BUILD_TOOLS=OFF",
		"-DLLVM_BUILD_UTILS=OFF",
		"-DLLVM_DEFAULT_TARGET_TRIPLE=" + targetTriple,
		"-DCLANG_BUILD_TOOLS=OFF",
		"-DCLANG_ENABLE_OBJC_REWRITER=ON",
		"-DLLD_BUILD_TOOLS=OFF",
		"-DLLVM_ENABLE_ZLIB=OFF",
		"-DLLVM_ENABLE_ZSTD=OFF",
		"-DLLVM_ENABLE_LIBXML2=OFF",
		"-DLLVM_ENABLE_TERMINFO=OFF",
	}, ccache...)
	if err := runTool(workDir, env, o.cmakeBin, llvmArgs...); err != nil {
		return err
	}
	if err := runTool(workDir, env, o.ninjaBin, "-C", llvmBuild, "install"); err != nil {
		return err
	}
	stageDir := filepath.Join(workDir, "stage")
	localCache := filepath.Join(workDir, "zig-local")
	globalCache := filepath.Join(workDir, "zig-global")
	env = append(env, "HOME="+filepath.Join(workDir, "home"))
	if err := runTool(o.srcDir, env, hostZig,
		"build",
		"--prefix", stageDir,
		"--search-prefix", targetLLVM,
		"--cache-dir", localCache,
		"--global-cache-dir", globalCache,
		"-Dflat", "-Dstatic-llvm", "-Doptimize=ReleaseFast", "-Dstrip",
		"-Dtarget="+targetTriple, "-Dcpu=baseline", "-Dversion-string="+zigVer,
	); err != nil {
		return err
	}
	if err := copyExecFile(filepath.Join(o.srcDir, "LICENSE"), filepath.Join(stageDir, "LICENSE"), 0o644); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}
