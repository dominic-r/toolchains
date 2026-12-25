"""Pure Starlark Rust/Cargo build rule invoking //tools/tip cargo-build."""

load("@rules_cc//cc:action_names.bzl", "ACTION_NAMES")
load("@rules_cc//cc:find_cc_toolchain.bzl", "find_cc_toolchain", "use_cc_toolchain")
load("@rules_cc//cc/common:cc_common.bzl", "cc_common")
load("@rules_foreign_cc//toolchains/native_tools:native_tools_toolchain.bzl", "tool_targets")
load("@tip_env//:env.bzl", "TIP_BUILD_CL", "TIP_BUILD_REV", "TIP_NATIVE_CACHE", "TIP_RELEASE", "TIP_VERSION")
load("@tip_deps//:deps.bzl", "HAS_TIP_RUST")
load("//bazel:native.bzl", "resolve_foreign_tool_bin", "single_dir_path")

def _tip_cargo_binary_impl(ctx):
    outs = [ctx.actions.declare_file(name) for name in ctx.attr.bins]
    args = [
        "cargo-build",
        "--src=" + ctx.file.cargo_toml.dirname,
        "--bins=" + ",".join(ctx.attr.bins),
        "--outs=" + ",".join([o.path for o in outs]),
        "--version=" + (ctx.attr.version if ctx.attr.version else TIP_VERSION),
        "--release=" + TIP_RELEASE,
        "--cl=" + TIP_BUILD_CL,
        "--rev=" + TIP_BUILD_REV,
    ]
    input_sets = [depset([ctx.file.cargo_toml]), ctx.attr.srcs[DefaultInfo].files]
    tool_sets = []
    for d in ctx.attr.dep_dirs:
        p = single_dir_path(d)
        if not p:
            fail("tip_cargo_binary: dep_dirs entry %s must produce a single directory" % d.label)
        args.append("--dep-dir=" + p)
        input_sets.append(d[DefaultInfo].files)
    if ctx.attr.use_toolchain_cc:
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
        args.extend([
            "--cc=" + cc_bin,
            "--cxx=" + cxx_bin,
            "--ar=" + ar_bin,
            "--cmake=" + resolve_foreign_tool_bin(cmake_tc.data, "cmake"),
        ])
        tool_sets.append(cc_toolchain.all_files)
        for t in tool_targets(cmake_tc.data):
            tool_sets.append(t[DefaultInfo].files)
    for k, v in sorted(ctx.attr.env.items()):
        args.append("--env=%s=%s" % (k, v))
    if ctx.file._rust_bin != None:
        rust_root = ctx.file._rust_bin.dirname.removesuffix("/bin")
        args.append("--rust-root=" + rust_root)
        tool_sets.append(depset([ctx.file._rust_bin]))
        tool_sets.append(ctx.attr._rust_tree[DefaultInfo].files)
    if ctx.attr.package:
        args.append("--package=" + ctx.attr.package)
    if TIP_NATIVE_CACHE:
        args.append("--cache-dir=" + TIP_NATIVE_CACHE)
    if ctx.attr.cargo_flags:
        args.append("--")
        args.extend(ctx.attr.cargo_flags)

    exec_reqs = {"requires-network": "1"}
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"
    ctx.actions.run(
        executable = ctx.executable._tip,
        inputs = depset(transitive = input_sets),
        tools = depset(transitive = tool_sets),
        outputs = outs,
        arguments = args,
        use_default_shell_env = True,
        execution_requirements = exec_reqs,
        mnemonic = "CargoBuild",
        progress_message = "Building Rust binaries %{label} (linux/amd64, d5-internal)",
    )
    return [DefaultInfo(files = depset(outs))]

_tip_cargo_binary = rule(
    implementation = _tip_cargo_binary_impl,
    attrs = {
        "srcs": attr.label(mandatory = True, doc = "Upstream Rust workspace source tree."),
        "cargo_toml": attr.label(mandatory = True, allow_single_file = True, doc = "Root Cargo.toml."),
        "package": attr.string(doc = "Optional Cargo workspace --package name."),
        "bins": attr.string_list(mandatory = True, doc = "Binary names to build and export."),
        "cargo_flags": attr.string_list(doc = "Extra flags passed to cargo build."),
        "dep_dirs": attr.label_list(doc = "Static C dependency prefix directories exposed as {DEP:<name>}."),
        "env": attr.string_dict(doc = "Extra environment variables passed to cargo build (supports {DEP:<name>}, {TIP_VERSION})."),
        "use_toolchain_cc": attr.bool(default = False, doc = "Use Bazel's hermetic CC/CXX/AR + CMake for C deps and linking."),
        "version": attr.string(doc = "Optional stamped version override for {TIP_VERSION}."),
        "_rust_bin": attr.label(
            default = "@tip_rust//:bin/rustc" if HAS_TIP_RUST else None,
            allow_single_file = True,
            cfg = "exec",
        ),
        "_rust_tree": attr.label(
            default = "@tip_rust//:tree" if HAS_TIP_RUST else None,
            cfg = "exec",
        ),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    },
    toolchains = use_cc_toolchain() + ["@rules_foreign_cc//toolchains:cmake_toolchain"],
    fragments = ["cpp"],
)

def tip_cargo_binary(name, **kwargs):
    """Manual-tagged linux/amd64 Cargo release build via //tools/tip cargo-build."""
    _tip_cargo_binary(name = name, tags = ["manual"], **kwargs)
