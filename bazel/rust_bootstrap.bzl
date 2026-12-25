"""Declarative Starlark rule for Rust x.py bootstrap toolchain builds."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _rust_bootstrap_toolchain_build_impl(ctx):
    spec = {
        "mode": "bootstrap_toml",
        "upstream_repo": ctx.attr.upstream_repo,
        "bootstrap_stage": ctx.attr.stage,
        "bootstrap_profile": ctx.attr.bootstrap_profile,
        "llvm_targets": ctx.attr.llvm_targets,
        "rust_build_targets": ctx.attr.build_targets,
        "rust_tools": ctx.attr.tools,
        "rust_channel": ctx.attr.channel,
        "description_prefix": ctx.attr.description_prefix,
        "debuginfo_level": ctx.attr.debuginfo_level,
        "rust_lld": ctx.attr.lld,
        "cargo_native_static": ctx.attr.cargo_native_static,
    }
    return run_native_spec(ctx, spec, upstream_sha = ctx.attr.upstream_sha)

_rust_bootstrap_toolchain_build = rule(
    implementation = _rust_bootstrap_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "RustBuild",
        include_network = True,
    ) | {
        "upstream_repo": attr.string(mandatory = True, doc = "HTTPS Git repository URL for submodule-complete checkout."),
        "upstream_sha": attr.string(mandatory = True, doc = "40-char upstream commit SHA."),
        "stage": attr.int(default = 1, doc = "Rust x.py bootstrap stage."),
        "bootstrap_profile": attr.string(default = "compiler", doc = "bootstrap.toml profile."),
        "llvm_targets": attr.string_list(mandatory = True, doc = "LLVM backend targets enabled in rustc."),
        "build_targets": attr.string_list(mandatory = True, doc = "Rust target triples to build."),
        "tools": attr.string_list(mandatory = True, doc = "Extended Rust tools to build (cargo, clippy, rustfmt)."),
        "channel": attr.string(default = "nightly", doc = "Rust release channel."),
        "description_prefix": attr.string(default = "d5-internal", doc = "Prefix for rustc version description."),
        "debuginfo_level": attr.int(default = 0, doc = "bootstrap.toml [rust] debuginfo-level."),
        "lld": attr.bool(default = True, doc = "Enable bundled rust-lld."),
        "cargo_native_static": attr.bool(default = True, doc = "Link native libraries statically into cargo."),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def rust_bootstrap_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative Rust x.py bootstrap toolchain build."""
    _rust_bootstrap_toolchain_build(name = name, **manual_tags(kwargs))
