"""Declarative Starlark rule for Make-based native toolchain builds."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _make_toolchain_build_impl(ctx):
    spec = {
        "mode": "make",
        "prefix_var": ctx.attr.prefix_var,
        "make_vars": ctx.attr.make_vars,
        "make_targets": ctx.attr.make_targets,
        "rpaths": ctx.attr.rpaths,
        "enable_rust_var": ctx.attr.enable_rust_var,
        "use_toolchain_cc": ctx.attr.use_toolchain_cc,
        "env": ctx.attr.env,
    }
    return run_native_spec(ctx, spec, use_rust = bool(ctx.attr.enable_rust_var))

_make_toolchain_build = rule(
    implementation = _make_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "MakeToolchainBuild",
        include_dep = True,
        include_rust = True,
    ) | {
        "prefix_var": attr.string(
            default = "prefix",
            doc = "Make variable assigned to the staging output prefix (empty to omit).",
        ),
        "make_vars": attr.string_dict(
            doc = "KEY=VALUE variables passed to make.",
        ),
        "make_targets": attr.string_list(
            default = ["install"],
            doc = "Targets passed to make.",
        ),
        "rpaths": attr.string_list(
            doc = "Runtime RPATH entries (e.g. '$ORIGIN/../lib') emitted into LDFLAGS.",
        ),
        "enable_rust_var": attr.string(
            doc = "Optional KEY=VALUE make variable set when @tip_rust is available (empty otherwise).",
        ),
        "use_toolchain_cc": attr.bool(
            default = False,
            doc = "Export Bazel CC/CXX/AR toolchain binaries in build env.",
        ),
        "env": attr.string_dict(
            doc = "Extra environment variables exported during make.",
        ),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def make_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative Make build for native toolchains."""
    _make_toolchain_build(name = name, **manual_tags(kwargs))
