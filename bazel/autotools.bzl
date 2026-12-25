"""Declarative Starlark rule for Autotools / configure+make native toolchain builds."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _configure_make_toolchain_build_impl(ctx):
    spec = {
        "mode": "configure_make",
        "run_autogen": ctx.attr.run_autogen,
        "configure_cmd": ctx.attr.configure_cmd,
        "prefix_flag": "--prefix=",
        "configure_flags": ctx.attr.configure_flags,
        "make_targets": ctx.attr.make_targets,
        "install_targets": ctx.attr.install_targets,
        "install_bins": ctx.attr.install_bins,
        "bin_symlinks": ctx.attr.bin_symlinks,
        "rewrite_shebang_prefix": ctx.attr.rewrite_shebang_prefix,
        "rewrite_shebang_to": ctx.attr.rewrite_shebang_to,
        "strip_dirs": ctx.attr.strip_dirs,
        "prune_dir_names": ctx.attr.prune_dir_names,
        "node_wrappers": ctx.attr.node_wrappers,
    }
    return run_native_spec(ctx, spec)

_configure_make_toolchain_build = rule(
    implementation = _configure_make_toolchain_build_impl,
    attrs = native_common_attrs(default_mnemonic = "ConfigureMakeToolchainBuild") | {
        "run_autogen": attr.bool(default = False, doc = "Run ./autogen.sh before configure."),
        "configure_cmd": attr.string_list(default = ["./configure"], doc = "Configure executable and leading args."),
        "configure_flags": attr.string_list(doc = "Flags passed to configure in addition to --prefix."),
        "make_targets": attr.string_list(doc = "Optional make build targets (empty runs default target)."),
        "install_targets": attr.string_list(default = ["install"], doc = "Make install targets (empty skips make install)."),
        "install_bins": attr.string_dict(doc = "Built relpath -> staged 0755 executable relpath."),
        "bin_symlinks": attr.string_dict(doc = "Symlink name -> target created inside <out>/bin if missing."),
        "rewrite_shebang_prefix": attr.string(doc = "Relative staged path prefix in #!<stage>/<prefix> shebangs to rewrite."),
        "rewrite_shebang_to": attr.string(doc = "Replacement shebang line (e.g. '#!/usr/bin/env python3')."),
        "strip_dirs": attr.string_list(doc = "Relative glob patterns of directories removed from staged output."),
        "prune_dir_names": attr.string_list(doc = "Directory basenames pruned recursively from staged output."),
        "node_wrappers": attr.bool(default = False, doc = "Replace Node JS bin symlinks with POSIX wrappers."),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def configure_make_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative configure+make build for native toolchains."""
    _configure_make_toolchain_build(name = name, **manual_tags(kwargs))
