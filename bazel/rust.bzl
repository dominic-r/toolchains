"""Pure Starlark Rust/Cargo build rule invoking //tools/tip cargo-build (zero shell scripts)."""

load("@tip_env//:env.bzl", "TIP_BUILD_CL", "TIP_BUILD_REV", "TIP_NATIVE_CACHE", "TIP_RELEASE")
load("@tip_rust//:info.bzl", "HAS_TIP_RUST")

def _tip_cargo_binary_impl(ctx):
    outs = [ctx.actions.declare_file(name) for name in ctx.attr.bins]
    args = [
        "cargo-build",
        "--src=" + ctx.file.cargo_toml.dirname,
        "--bins=" + ",".join(ctx.attr.bins),
        "--outs=" + ",".join([o.path for o in outs]),
        "--release=" + TIP_RELEASE,
        "--cl=" + TIP_BUILD_CL,
        "--rev=" + TIP_BUILD_REV,
    ]
    tool_sets = []
    if ctx.file._rust_bin != None:
        # bin/rustc -> strip /bin to get self-hosted @tip_rust sysroot.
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
        inputs = depset([ctx.file.cargo_toml], transitive = [ctx.attr.srcs[DefaultInfo].files]),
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
        "_rust_bin": attr.label(
            default = "@tip_rust//:bin/rustc" if HAS_TIP_RUST else None,
            allow_single_file = True,
            cfg = "exec",
        ),
        "_rust_tree": attr.label(
            default = "@tip_rust//:tree",
            cfg = "exec",
        ),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    },
)

def tip_cargo_binary(name, **kwargs):
    """Manual-tagged linux/amd64 Cargo release build via //tools/tip cargo-build."""
    _tip_cargo_binary(name = name, tags = ["manual"], **kwargs)
