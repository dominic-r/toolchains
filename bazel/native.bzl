"""Pure Starlark native toolchain build rule invoking //tools/tip native-build (zero shell scripts)."""

load("@rules_cc//cc:action_names.bzl", "ACTION_NAMES")
load("@rules_cc//cc:find_cc_toolchain.bzl", "find_cc_toolchain", "use_cc_toolchain")
load("@rules_cc//cc/common:cc_common.bzl", "cc_common")
load("@rules_foreign_cc//toolchains/native_tools:native_tools_toolchain.bzl", "tool_targets")
load("@tip_env//:env.bzl", "TIP_BUILD_REV", "TIP_NATIVE_CACHE", "TIP_RELEASE")
load("@tip_rust//:info.bzl", "HAS_TIP_RUST")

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

def _native_toolchain_build_impl(ctx):
    out = ctx.actions.declare_directory(ctx.label.name + "/" + ctx.attr.out_dir)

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
    if ctx.file.extra_root != None:
        input_sets.append(depset([ctx.file.extra_root]))
    for extra in ctx.attr.extra_srcs:
        input_sets.append(extra[DefaultInfo].files)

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

    args = [
        "native-build",
        "--kind=" + ctx.attr.kind,
        "--src=" + ctx.file.root_file.dirname,
        "--out=" + out.path,
        "--cmake=" + _resolve_foreign_tool_bin(cmake_tc.data, "cmake"),
        "--ninja=" + _resolve_foreign_tool_bin(ninja_tc.data, "ninja"),
        "--cc=" + cc_bin,
        "--cxx=" + cxx_bin,
        "--ar=" + ar_bin,
        "--release=" + TIP_RELEASE,
        "--rev=" + TIP_BUILD_REV,
    ]
    if ctx.attr.upstream_sha:
        args.append("--upstream-sha=" + ctx.attr.upstream_sha)
    if ctx.attr.use_rust and ctx.file._rust_bin != None:
        args.append("--rust-root=" + ctx.file._rust_bin.dirname.removesuffix("/bin"))
    if ctx.file.extra_root != None:
        args.append("--extra-src=" + ctx.file.extra_root.dirname)
    if ctx.attr.host_tool != None:
        host_files = ctx.attr.host_tool[DefaultInfo].files.to_list()
        if len(host_files) == 1:
            args.append("--host-tool=" + host_files[0].path)
    if ctx.file.boot_jdk_root != None:
        args.append("--boot-jdk=" + ctx.file.boot_jdk_root.dirname)
    if TIP_NATIVE_CACHE:
        args.append("--cache-dir=" + TIP_NATIVE_CACHE)

    exec_reqs = {}
    if ctx.attr.kind in ("copybara", "rust"):
        exec_reqs["requires-network"] = "1"
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"

    ctx.actions.run(
        executable = ctx.executable._tip,
        arguments = args,
        inputs = depset(transitive = input_sets),
        tools = depset(transitive = tool_sets),
        outputs = [out],
        use_default_shell_env = True,
        execution_requirements = exec_reqs,
        mnemonic = ctx.attr.mnemonic,
        progress_message = "Building %s (%s, linux/amd64)" % (ctx.label, ctx.attr.kind),
    )
    return [DefaultInfo(files = depset([out]))]

_native_toolchain_build = rule(
    implementation = _native_toolchain_build_impl,
    attrs = {
        "kind": attr.string(mandatory = True),
        "srcs": attr.label(mandatory = True),
        "root_file": attr.label(mandatory = True, allow_single_file = True),
        "extra_srcs": attr.label_list(),
        "extra_root": attr.label(allow_single_file = True),
        "host_tool": attr.label(cfg = "exec"),
        "boot_jdk_root": attr.label(allow_single_file = True, cfg = "exec"),
        "boot_jdk_files": attr.label(cfg = "exec"),
        "upstream_sha": attr.string(),
        "use_rust": attr.bool(default = False),
        "_rust_bin": attr.label(
            default = "@tip_rust//:bin/rustc" if HAS_TIP_RUST else None,
            allow_single_file = True,
            cfg = "exec",
        ),
        "_rust_tree": attr.label(
            default = "@tip_rust//:tree",
            cfg = "exec",
        ),
        "out_dir": attr.string(mandatory = True),
        "mnemonic": attr.string(default = "NativeToolchainBuild"),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    },
    toolchains = use_cc_toolchain() + [
        "@rules_foreign_cc//toolchains:cmake_toolchain",
        "@rules_foreign_cc//toolchains:ninja_toolchain",
    ],
    fragments = ["cpp"],
)

def native_toolchain_build(name, **kwargs):
    """Manual-tagged, GCS-cacheable native toolchain build via //tools/tip native-build."""
    tags = list(kwargs.pop("tags", []))
    if "manual" not in tags:
        tags.append("manual")
    _native_toolchain_build(name = name, tags = tags, **kwargs)
