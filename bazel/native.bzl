"""Declarative Starlark rule for native C/C++/CMake/Autotools/JVM/Rust toolchain builds."""

load("@rules_cc//cc:action_names.bzl", "ACTION_NAMES")
load("@rules_cc//cc:find_cc_toolchain.bzl", "find_cc_toolchain", "use_cc_toolchain")
load("@rules_cc//cc/common:cc_common.bzl", "cc_common")
load("@rules_foreign_cc//toolchains/native_tools:native_tools_toolchain.bzl", "tool_targets")
load("@tip_env//:env.bzl", "TIP_BUILD_REV", "TIP_NATIVE_CACHE", "TIP_RELEASE")
load("@tip_rust//:info.bzl", "HAS_TIP_RUST")

_NATIVE_PRELUDE = """set -euo pipefail
abs_dir() { (cd "$1" && pwd); }
abs_file() { printf '%s/%s' "$(abs_dir "$(dirname "$1")")" "$(basename "$1")"; }
resolve_bin() {
  if [ -n "$1" ] && [ -e "$1" ]; then abs_file "$1"; else command -v "$2" || true; fi
}

SRC="$(abs_dir "$1")"
OUT="$(abs_dir "$(dirname "$2")")/$(basename "$2")"
EXTRA_OUT=""
if [ -n "$3" ]; then EXTRA_OUT="$(abs_dir "$(dirname "$3")")/$(basename "$3")"; fi
CMAKE="$(resolve_bin "$4" cmake)"
NINJA="$(resolve_bin "$5" ninja)"
CC="$(abs_file "$6")"
if [ "$(basename "$CC")" = "c++" ] && [ -f "$(dirname "$CC")/cc" ]; then
  CC="$(dirname "$CC")/cc"
fi
CXX="$(abs_file "$7")"
AR="$(abs_file "$8")"
TIP_RELEASE="$9"
TIP_BUILD_REV="${10}"
UPSTREAM_SHA="${11}"
HOST_TOOL=""
if [ -n "${12}" ]; then HOST_TOOL="$(abs_dir "${12}")"; fi
DEP_DIR=""
if [ -n "${13}" ]; then DEP_DIR="$(abs_dir "${13}")"; fi
BOOT_JDK=""
if [ -n "${14}" ]; then BOOT_JDK="$(abs_dir "${14}")"; fi
RUST_ROOT=""
if [ -n "${15}" ]; then RUST_ROOT="$(abs_dir "${15}")"; fi
NATIVE_CACHE="${16}"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/d5-native.XXXXXX")"
STAGE="$WORK/stage"
STAGE_EXTRA="$WORK/stage-extra"
mkdir -p "$STAGE" "$STAGE_EXTRA"
trap 'rm -rf "$WORK"' EXIT

JOBS="$(nproc 2>/dev/null || echo 4)"
export EXT_BUILD_ROOT="$(pwd)"
export ZIG_GLOBAL_CACHE_DIR="$WORK/zig-cache"
export ZIG_LOCAL_CACHE_DIR="$WORK/zig-cache"
if [ -z "${HOME:-}" ]; then mkdir -p "$WORK/home"; export HOME="$WORK/home"; fi
if [ -z "${USER:-}" ]; then export USER="root"; fi
CACHE_ROOT="${NATIVE_CACHE:-$WORK}"
if [ -z "${XDG_CACHE_HOME:-}" ]; then mkdir -p "$CACHE_ROOT/xdg-cache"; export XDG_CACHE_HOME="$CACHE_ROOT/xdg-cache"; fi
if [ -z "${BAZELISK_HOME:-}" ]; then mkdir -p "$CACHE_ROOT/bazelisk"; export BAZELISK_HOME="$CACHE_ROOT/bazelisk"; fi

CCACHE_CMAKE_FLAGS=()
if [ -n "$NATIVE_CACHE" ] && command -v ccache >/dev/null 2>&1; then
  mkdir -p "$NATIVE_CACHE/ccache"
  export CCACHE_DIR="$NATIVE_CACHE/ccache"
  export CCACHE_NOHASHDIR=1
  export CCACHE_SLOPPINESS="time_macros,include_file_mtime,include_file_ctime"
  CCACHE_CMAKE_FLAGS=(-DCMAKE_C_COMPILER_LAUNCHER=ccache -DCMAKE_CXX_COMPILER_LAUNCHER=ccache)
fi

if [ -n "$RUST_ROOT" ]; then
  export PATH="$RUST_ROOT/bin:${PATH:-/usr/local/bin:/usr/bin:/bin}"
  export CARGO="$RUST_ROOT/bin/cargo"
  export RUSTC="$RUST_ROOT/bin/rustc"
  export LD_LIBRARY_PATH="$RUST_ROOT/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
fi

stage_src() {
  mkdir -p "$WORK/src"
  cp -RL "$SRC/." "$WORK/src/"
  chmod -R u+w "$WORK/src"
  rm -f "$WORK/src/BUILD.bazel" "$WORK/src/BUILD" "$WORK/src/WORKSPACE" "$WORK/src/commit.bzl"
}

finish_out() {
  local src_dir="${1:-$STAGE}"
  local dst_dir="${2:-$OUT}"
  rm -rf "$dst_dir"
  mkdir -p "$(dirname "$dst_dir")"
  mv "$src_dir" "$dst_dir" 2>/dev/null || { mkdir -p "$dst_dir" && cp -a "$src_dir/." "$dst_dir/"; }
}
"""

def _resolve_foreign_tool_bin(tc_data, bin_name):
    if bin_name == "ninja" and tc_data.env:
        real = tc_data.env.get("REAL_NINJA", "")
        if real and (real.startswith("external/") or real.startswith("bazel-out/") or real.startswith("/")):
            return real
    rel = tc_data.path
    if rel and (rel.startswith("external/") or rel.startswith("bazel-out/") or rel.startswith("/")):
        return rel
    for t in tool_targets(tc_data):
        files = t[DefaultInfo].files.to_list()
        for f in files:
            if f.is_directory and rel:
                return f.path + "/" + rel
            if rel and f.path.endswith("/" + rel):
                return f.path
        for f in files:
            if not f.is_directory and f.basename == bin_name:
                return f.path
    return rel

def _single_dir_path(target):
    if target == None:
        return ""
    files = target[DefaultInfo].files.to_list()
    return files[0].path if len(files) == 1 else ""

def _native_toolchain_build_impl(ctx):
    out = ctx.actions.declare_directory(ctx.label.name + "/" + ctx.attr.out_dir)
    outputs = [out]
    extra_out = None
    if ctx.attr.extra_out_dir:
        extra_out = ctx.actions.declare_directory(ctx.label.name + "/" + ctx.attr.extra_out_dir)
        outputs.append(extra_out)

    cc_toolchain = find_cc_toolchain(ctx)
    feature_cfg = cc_common.configure_features(
        ctx = ctx,
        cc_toolchain = cc_toolchain,
        requested_features = ctx.features,
        unsupported_features = ctx.disabled_features,
    )
    cc_bin = cc_common.get_tool_for_action(feature_configuration = feature_cfg, action_name = ACTION_NAMES.c_compile)
    cxx_bin = cc_common.get_tool_for_action(feature_configuration = feature_cfg, action_name = ACTION_NAMES.cpp_compile)
    ar_bin = cc_common.get_tool_for_action(feature_configuration = feature_cfg, action_name = ACTION_NAMES.cpp_link_static_library)

    cmake_tc = ctx.toolchains["@rules_foreign_cc//toolchains:cmake_toolchain"]
    ninja_tc = ctx.toolchains["@rules_foreign_cc//toolchains:ninja_toolchain"]

    input_sets = [
        depset([ctx.file.root_file]),
        ctx.attr.srcs[DefaultInfo].files,
    ]
    if ctx.attr.dep_dir != None:
        input_sets.append(ctx.attr.dep_dir[DefaultInfo].files)

    tool_sets = [cc_toolchain.all_files]
    for t in tool_targets(cmake_tc.data) + tool_targets(ninja_tc.data):
        tool_sets.append(t[DefaultInfo].files)
    if ctx.attr.host_tool != None:
        tool_sets.append(ctx.attr.host_tool[DefaultInfo].files)
    if ctx.file.boot_jdk_root != None:
        tool_sets.append(depset([ctx.file.boot_jdk_root]))
    if ctx.attr.boot_jdk_files != None:
        tool_sets.append(ctx.attr.boot_jdk_files[DefaultInfo].files)
    if ctx.attr.use_rust and ctx.file._rust_bin != None:
        tool_sets.append(depset([ctx.file._rust_bin]))
        tool_sets.append(ctx.attr._rust_tree[DefaultInfo].files)

    rust_root = ""
    if ctx.attr.use_rust and ctx.file._rust_bin != None:
        rust_root = ctx.file._rust_bin.dirname.removesuffix("/bin")

    args = ctx.actions.args()
    args.add_all([
        ctx.file.root_file.dirname,
        out.path,
        extra_out.path if extra_out != None else "",
        _resolve_foreign_tool_bin(cmake_tc.data, "cmake"),
        _resolve_foreign_tool_bin(ninja_tc.data, "ninja"),
        cc_bin,
        cxx_bin,
        ar_bin,
        TIP_RELEASE,
        TIP_BUILD_REV,
        ctx.attr.upstream_sha,
        _single_dir_path(ctx.attr.host_tool),
        _single_dir_path(ctx.attr.dep_dir),
        ctx.file.boot_jdk_root.dirname if ctx.file.boot_jdk_root != None else "",
        rust_root,
        TIP_NATIVE_CACHE,
    ])

    exec_reqs = {}
    if ctx.attr.requires_network:
        exec_reqs["requires-network"] = "1"
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"

    ctx.actions.run_shell(
        command = _NATIVE_PRELUDE + "\n" + ctx.attr.build_script + "\n",
        arguments = [args],
        inputs = depset(transitive = input_sets),
        tools = depset(transitive = tool_sets),
        outputs = outputs,
        use_default_shell_env = True,
        execution_requirements = exec_reqs,
        mnemonic = ctx.attr.mnemonic,
        progress_message = "Building %s (linux/amd64)" % ctx.label,
    )
    providers = [DefaultInfo(files = depset([out]))]
    if extra_out != None:
        providers.append(OutputGroupInfo(extra = depset([extra_out])))
    return providers

_native_toolchain_build = rule(
    implementation = _native_toolchain_build_impl,
    attrs = {
        "srcs": attr.label(mandatory = True),
        "root_file": attr.label(mandatory = True, allow_single_file = True),
        "build_script": attr.string(mandatory = True),
        "out_dir": attr.string(mandatory = True),
        "extra_out_dir": attr.string(),
        "host_tool": attr.label(cfg = "exec"),
        "dep_dir": attr.label(),
        "boot_jdk_root": attr.label(allow_single_file = True, cfg = "exec"),
        "boot_jdk_files": attr.label(cfg = "exec"),
        "upstream_sha": attr.string(),
        "use_rust": attr.bool(default = False),
        "requires_network": attr.bool(default = False),
        "_rust_bin": attr.label(
            default = "@tip_rust//:bin/rustc" if HAS_TIP_RUST else None,
            allow_single_file = True,
            cfg = "exec",
        ),
        "_rust_tree": attr.label(
            default = "@tip_rust//:tree",
            cfg = "exec",
        ),
        "mnemonic": attr.string(default = "NativeToolchainBuild"),
    },
    toolchains = use_cc_toolchain() + [
        "@rules_foreign_cc//toolchains:cmake_toolchain",
        "@rules_foreign_cc//toolchains:ninja_toolchain",
    ],
    fragments = ["cpp"],
)

def native_toolchain_build(name, **kwargs):
    """Manual-tagged, remote-cacheable native toolchain build via declarative Starlark shell action."""
    tags = list(kwargs.pop("tags", []))
    if "manual" not in tags:
        tags.append("manual")
    _native_toolchain_build(name = name, tags = tags, **kwargs)
