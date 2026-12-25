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
        "pre_make_targets": ctx.attr.pre_make_targets,
        "kconfig_overrides": ctx.attr.kconfig_overrides,
        "make_vars": ctx.attr.make_vars,
        "make_targets": ctx.attr.make_targets,
        "rpaths": ctx.attr.rpaths,
        "enable_rust_var": ctx.attr.enable_rust_var,
        "use_toolchain_cc": ctx.attr.use_toolchain_cc,
        "env": ctx.attr.env,
        "install_bins": ctx.attr.install_bins,
        "bin_symlinks": ctx.attr.bin_symlinks,
        "stage_dep_files": ctx.attr.stage_dep_files,
    }
    return run_native_spec(ctx, spec, use_rust = bool(ctx.attr.enable_rust_var))

_MAKE_EXTRA_ATTRS = {
    "prefix_var": attr.string(
        default = "prefix",
        doc = "Make variable assigned to the staging output prefix (empty to omit).",
    ),
    "pre_make_targets": attr.string_list(
        doc = "Sequential make targets executed before parallel build (e.g. ['defconfig']).",
    ),
    "kconfig_overrides": attr.string_dict(
        doc = "Kconfig symbol overrides applied to .config before running make oldconfig.",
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
    "install_bins": attr.string_dict(
        doc = "Built relpath -> staged 0755 executable relpath.",
    ),
    "bin_symlinks": attr.string_dict(
        doc = "Symlink name -> target created inside <out>/bin if missing.",
    ),
    "stage_dep_files": attr.string_dict(
        doc = "Dep-prefixed relpath ('<dep>:<src>') -> staged output relpath.",
    ),
}

_make_toolchain_build = rule(
    implementation = _make_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "MakeToolchainBuild",
        include_dep = True,
        include_rust = False,
    ) | _MAKE_EXTRA_ATTRS,
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

_make_toolchain_build_rust = rule(
    implementation = _make_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "MakeToolchainBuild",
        include_dep = True,
        include_rust = True,
    ) | _MAKE_EXTRA_ATTRS,
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def make_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative Make build for native toolchains."""
    if kwargs.get("enable_rust_var"):
        _make_toolchain_build_rust(name = name, **manual_tags(kwargs))
    else:
        _make_toolchain_build(name = name, **manual_tags(kwargs))
