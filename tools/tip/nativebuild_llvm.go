package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func buildLLVMTblgen(o nativeOpts, workDir string) error {
	env, ccache := baseBuildEnv(workDir, o.nativeCache)
	buildDir := filepath.Join(workDir, "build")
	cmakeArgs := append([]string{
		"-G", "Ninja",
		"-S", filepath.Join(o.srcDir, "llvm"),
		"-B", buildDir,
		"-DCMAKE_MAKE_PROGRAM=" + o.ninjaBin,
		"-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_C_COMPILER=" + o.ccBin,
		"-DCMAKE_CXX_COMPILER=" + o.cxxBin,
		"-DCMAKE_ASM_COMPILER=" + o.ccBin,
		"-DCMAKE_AR=" + o.arBin,
		"-DLLVM_ENABLE_PROJECTS=clang",
		"-DLLVM_TARGETS_TO_BUILD=X86;AArch64;WebAssembly",
		"-DLLVM_ENABLE_ASSERTIONS=OFF",
		"-DLLVM_INCLUDE_TESTS=OFF",
		"-DLLVM_INCLUDE_EXAMPLES=OFF",
		"-DLLVM_INCLUDE_BENCHMARKS=OFF",
		"-DLLVM_INCLUDE_DOCS=OFF",
		"-DLLVM_INCLUDE_UTILS=OFF",
		"-DLLVM_ENABLE_ZLIB=OFF",
		"-DLLVM_ENABLE_ZSTD=OFF",
		"-DLLVM_ENABLE_LIBXML2=OFF",
		"-DLLVM_ENABLE_TERMINFO=OFF",
		"-DCLANG_INCLUDE_TESTS=OFF",
		"-DCLANG_INCLUDE_DOCS=OFF",
	}, ccache...)
	if err := runTool(workDir, env, o.cmakeBin, cmakeArgs...); err != nil {
		return err
	}
	if err := runTool(workDir, env, o.ninjaBin, "-C", buildDir, "llvm-tblgen", "clang-tblgen"); err != nil {
		return err
	}
	_ = os.RemoveAll(o.outDir)
	for _, bin := range []string{"llvm-tblgen", "clang-tblgen"} {
		if err := copyExecFile(filepath.Join(buildDir, "bin", bin), filepath.Join(o.outDir, bin), 0o755); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(buildDir, "bin", "llvm-min-tblgen")); err == nil {
		_ = copyExecFile(filepath.Join(buildDir, "bin", "llvm-min-tblgen"), filepath.Join(o.outDir, "llvm-min-tblgen"), 0o755)
	}
	return nil
}

// buildCPUModelObj compiles LLVM's own compiler-rt x86 cpu_model runtime so Clang's Lexer.cpp
// __builtin_cpu_supports links cleanly under hermetic zig-cc without missing __cpu_model symbols.
func buildCPUModelObj(o nativeOpts, env []string, workDir string) (string, error) {
	objPath := filepath.Join(workDir, "cpu_model.o")
	builtinsDir := filepath.Join(o.srcDir, "compiler-rt", "lib", "builtins")
	for _, rel := range []string{
		filepath.Join("cpu_model", "x86.c"),
		"cpu_model.c",
	} {
		src := filepath.Join(builtinsDir, rel)
		if _, err := os.Stat(src); err == nil {
			if err := runTool(workDir, env, o.ccBin, "-c", "-O2", "-I", builtinsDir, "-o", objPath, src); err != nil {
				return "", fmt.Errorf("compile %s: %w", rel, err)
			}
			return objPath, nil
		}
	}
	return "", fmt.Errorf("llvm cpu_model source not found under %s", builtinsDir)
}

func buildLLVM(o nativeOpts, workDir string) error {
	env, ccache := baseBuildEnv(workDir, o.nativeCache)
	stageDir := filepath.Join(workDir, "stage")
	buildDir := filepath.Join(workDir, "build")
	cpuModelObj, err := buildCPUModelObj(o, env, workDir)
	if err != nil {
		return err
	}
	cmakeArgs := append([]string{
		"-G", "Ninja",
		"-S", filepath.Join(o.srcDir, "llvm"),
		"-B", buildDir,
		"-DCMAKE_MAKE_PROGRAM=" + o.ninjaBin,
		"-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_INSTALL_PREFIX=" + stageDir,
		"-DCMAKE_C_COMPILER=" + o.ccBin,
		"-DCMAKE_CXX_COMPILER=" + o.cxxBin,
		"-DCMAKE_ASM_COMPILER=" + o.ccBin,
		"-DCMAKE_AR=" + o.arBin,
		"-DCMAKE_EXE_LINKER_FLAGS=-s " + cpuModelObj,
		"-DCMAKE_SHARED_LINKER_FLAGS=" + cpuModelObj,
		"-DLLVM_VERSION_SUFFIX=-d5-" + o.release,
		"-DLLVM_ENABLE_PROJECTS=clang;lld",
		"-DLLVM_ENABLE_RUNTIMES=compiler-rt;libcxx;libcxxabi;libunwind",
		"-DLLVM_TARGETS_TO_BUILD=X86;AArch64;WebAssembly",
		"-DLLVM_DEFAULT_TARGET_TRIPLE=x86_64-unknown-linux-gnu",
		"-DLLVM_ENABLE_ASSERTIONS=OFF",
		"-DLLVM_INCLUDE_TESTS=OFF",
		"-DLLVM_INCLUDE_EXAMPLES=OFF",
		"-DLLVM_INCLUDE_BENCHMARKS=OFF",
		"-DLLVM_INCLUDE_DOCS=OFF",
		"-DLLVM_INCLUDE_UTILS=OFF",
		"-DLLVM_ENABLE_BINDINGS=OFF",
		"-DLLVM_ENABLE_LIBEDIT=OFF",
		"-DLLVM_ENABLE_LIBPFM=OFF",
		"-DLLVM_ENABLE_LIBXML2=OFF",
		"-DLLVM_ENABLE_OCAMLDOC=OFF",
		"-DLLVM_ENABLE_TERMINFO=OFF",
		"-DLLVM_ENABLE_Z3_SOLVER=OFF",
		"-DLLVM_ENABLE_ZLIB=OFF",
		"-DLLVM_ENABLE_ZSTD=OFF",
		"-DCLANG_INCLUDE_DOCS=OFF",
		"-DCLANG_INCLUDE_TESTS=OFF",
		"-DLIBCXX_ENABLE_SHARED=OFF",
		"-DLIBCXX_ENABLE_STATIC=ON",
		"-DLIBCXXABI_ENABLE_SHARED=OFF",
		"-DLIBCXXABI_ENABLE_STATIC=ON",
		"-DLIBUNWIND_ENABLE_SHARED=OFF",
		"-DLIBUNWIND_ENABLE_STATIC=ON",
		"-DLIBCXX_USE_COMPILER_RT=ON",
		"-DLIBCXXABI_USE_COMPILER_RT=ON",
		"-DLIBCXXABI_USE_LLVM_UNWINDER=ON",
		"-DCOMPILER_RT_BUILD_SANITIZERS=OFF",
		"-DCOMPILER_RT_BUILD_XRAY=OFF",
		"-DCOMPILER_RT_BUILD_LIBFUZZER=OFF",
		"-DCOMPILER_RT_BUILD_PROFILE=OFF",
		"-DCOMPILER_RT_BUILD_MEMPROF=OFF",
		"-DCOMPILER_RT_BUILD_ORC=OFF",
		"-DCOMPILER_RT_BUILD_CTX_PROFILE=OFF",
		"-DLLVM_DISTRIBUTION_COMPONENTS=clang;clang-resource-headers;lld;llvm-ar;llvm-objcopy;llvm-strip;llvm-ranlib;runtimes",
	}, ccache...)
	if o.hostToolDir != "" {
		llvmTblgen := filepath.Join(o.hostToolDir, "llvm-tblgen")
		clangTblgen := filepath.Join(o.hostToolDir, "clang-tblgen")
		if _, err := os.Stat(llvmTblgen); err == nil {
			cmakeArgs = append(cmakeArgs, "-DLLVM_TABLEGEN="+llvmTblgen)
		}
		if _, err := os.Stat(clangTblgen); err == nil {
			cmakeArgs = append(cmakeArgs, "-DCLANG_TABLEGEN="+clangTblgen)
		}
	}
	if err := runTool(workDir, env, o.cmakeBin, cmakeArgs...); err != nil {
		return err
	}
	if err := runTool(workDir, env, o.ninjaBin, "-C", buildDir, "install-distribution"); err != nil {
		return err
	}
	if err := copyExecFile(filepath.Join(o.srcDir, "LICENSE.TXT"), filepath.Join(stageDir, "LICENSE.TXT"), 0o644); err != nil {
		return err
	}
	return replaceDir(stageDir, o.outDir)
}
