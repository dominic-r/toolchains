"""wasi_sdk_cc_config: the C/C++ toolchain config of @wasi_sdk (bazel/toolchains.bzl)."""

load("@rules_cc//cc:action_names.bzl", "ACTION_NAMES")
load("@rules_cc//cc:cc_toolchain_config_lib.bzl", "action_config", "artifact_name_pattern", "tool", "tool_path")
load("@rules_cc//cc/common:cc_common.bzl", "cc_common")
load("@rules_cc//cc/toolchains:cc_toolchain_config_info.bzl", "CcToolchainConfigInfo")

_COMPILE_FEATURES = [
    "legacy_compile_flags",
    "user_compile_flags",
    "sysroot",
    "unfiltered_compile_flags",
    "compiler_input_flags",
    "compiler_output_flags",
]

def _wasi_sdk_cc_config_impl(ctx):
    return cc_common.create_cc_toolchain_config_info(
        ctx = ctx,
        toolchain_identifier = "wasi_sdk",
        compiler = "clang",
        target_cpu = "wasm32",
        target_system_name = "wasm32-wasip1",
        target_libc = "wasi",
        abi_version = "wasip1",
        abi_libc_version = "wasi",
        # C compiles with clang; C++ compiles and every link with clang++ ("gcc" below), which links libc++.
        action_configs = [
            action_config(action_name = a, enabled = True, tools = [tool(path = "bin/clang")], implies = _COMPILE_FEATURES)
            for a in [ACTION_NAMES.c_compile, ACTION_NAMES.assemble, ACTION_NAMES.preprocess_assemble]
        ],
        tool_paths = [
            tool_path(name = "ar", path = "bin/llvm-ar"),
            tool_path(name = "cpp", path = "bin/clang-cpp"),
            tool_path(name = "gcc", path = "bin/clang++"),
            tool_path(name = "ld", path = "bin/wasm-ld"),
            tool_path(name = "nm", path = "bin/llvm-nm"),
            tool_path(name = "objdump", path = "bin/llvm-objdump"),
            tool_path(name = "strip", path = "bin/llvm-strip"),
        ],
        artifact_name_patterns = [artifact_name_pattern(category_name = "executable", prefix = "", extension = ".wasm")],
        cxx_builtin_include_directories = ctx.attr.include_dirs,
    )

wasi_sdk_cc_config = rule(
    implementation = _wasi_sdk_cc_config_impl,
    doc = """The C/C++ toolchain config of @wasi_sdk, with no compile or link flags of its own.

wasi-sdk's clang.cfg names the target and sysroot. The config declares no supports_pic feature, so nothing compiles
with -fPIC, as with wasi-sdk's CMake toolchain file.
""",
    attrs = {
        "include_dirs": attr.string_list(doc = "Where clang finds its built-in headers, as absolute paths."),
    },
    provides = [CcToolchainConfigInfo],
)
