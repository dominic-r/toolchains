"""Declarative Starlark rule for Meson + Ninja native toolchain builds."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _meson_toolchain_build_impl(ctx):
    spec = {
        "mode": "meson",
        "use_toolchain_cc": ctx.attr.use_toolchain_cc,
        "env": ctx.attr.env,
        "meson_options": ctx.attr.meson_options,
        "build_targets": ctx.attr.build_targets,
        "stage_build_bins": ctx.attr.stage_build_bins,
        "stage_dep_files": ctx.attr.stage_dep_files,
    }
    return run_native_spec(ctx, spec)

_meson_toolchain_build = rule(
    implementation = _meson_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "MesonToolchainBuild",
        include_dep = True,
        include_meson = True,
    ) | {
        "use_toolchain_cc": attr.bool(default = True, doc = "Export Bazel CC/CXX/AR toolchain binaries in build env."),
        "env": attr.string_dict(doc = "Extra environment variables exported during meson setup and ninja."),
        "meson_options": attr.string_dict(doc = "KEY=VALUE options passed to meson setup as -DKEY=VALUE."),
        "build_targets": attr.string_list(mandatory = True, doc = "Ninja targets to build."),
        "stage_build_bins": attr.string_dict(doc = "Build-dir relpath -> staged 0755 executable relpath."),
        "stage_dep_files": attr.string_dict(doc = "Dep-prefixed relpath ('<dep>:<src>') -> staged output relpath."),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def meson_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative Meson + Ninja build for native toolchains."""
    _meson_toolchain_build(name = name, **manual_tags(kwargs))
