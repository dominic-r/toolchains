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
        "use_toolchain_cc": ctx.attr.use_toolchain_cc,
        "env": ctx.attr.env,
        "make_vars": ctx.attr.make_vars,
        "make_targets": ctx.attr.make_targets,
        "install_targets": ctx.attr.install_targets,
        "post_install_make_vars": ctx.attr.post_install_make_vars,
        "post_install_make_targets": ctx.attr.post_install_make_targets,
        "install_bins": ctx.attr.install_bins,
        "stage_dep_files": ctx.attr.stage_dep_files,
        "openssl_fips_install": ctx.attr.openssl_fips_install,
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
    attrs = native_common_attrs(
        default_mnemonic = "ConfigureMakeToolchainBuild",
        include_dep = True,
        include_post_install = True,
    ) | {
        "run_autogen": attr.bool(default = False, doc = "Run ./autogen.sh before configure."),
        "configure_cmd": attr.string_list(default = ["./configure"], doc = "Configure executable and leading args."),
        "configure_flags": attr.string_list(doc = "Flags passed to configure in addition to --prefix."),
        "use_toolchain_cc": attr.bool(default = False, doc = "Export Bazel CC/CXX/AR toolchain binaries in build env."),
        "env": attr.string_dict(doc = "Extra environment variables exported during configure and make."),
        "make_vars": attr.string_dict(doc = "KEY=VALUE variables passed to make build and install."),
        "make_targets": attr.string_list(doc = "Optional make build targets (empty runs default target)."),
        "install_targets": attr.string_list(default = ["install"], doc = "Make install targets (empty skips make install)."),
        "post_install_make_vars": attr.string_dict(doc = "KEY=VALUE variables passed when building post_install_src."),
        "post_install_make_targets": attr.string_list(default = ["install"], doc = "Targets passed to post_install_src make."),
        "install_bins": attr.string_dict(doc = "Built relpath -> staged 0755 executable relpath."),
        "stage_dep_files": attr.string_dict(doc = "Dep-prefixed relpath ('<dep>:<src>') -> staged output relpath."),
        "openssl_fips_install": attr.bool(default = False, doc = "Run staged bin/openssl fipsinstall and emit ssl/openssl-fips.cnf."),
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
