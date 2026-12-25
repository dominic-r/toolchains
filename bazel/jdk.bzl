"""Declarative Starlark rule for OpenJDK builds."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _jdk_toolchain_build_impl(ctx):
    spec = {
        "mode": "configure_make",
        "configure_cmd": ["bash", "configure"],
        "configure_flags": [
            "--with-jvm-variants=" + ctx.attr.jvm_variants,
            "--with-vendor-name=" + ctx.attr.vendor_name,
            "--with-vendor-url=" + ctx.attr.vendor_url,
            "--with-version-opt=" + ctx.attr.version_opt_prefix + "{TIP_RELEASE}",
            "--with-num-cores={JOBS}",
        ] + list(ctx.attr.configure_flags),
        "boot_jdk_flag": "--with-boot-jdk",
        "make_targets": [ctx.attr.make_target],
        "make_jobs_var": "JOBS",
        "output_subdir": ctx.attr.image_dir,
    }
    return run_native_spec(ctx, spec)

_jdk_toolchain_build = rule(
    implementation = _jdk_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "OpenJDKBuild",
        include_jdk = True,
    ) | {
        "jvm_variants": attr.string(default = "server", doc = "OpenJDK --with-jvm-variants value."),
        "vendor_name": attr.string(default = "d5-internal", doc = "OpenJDK --with-vendor-name value."),
        "vendor_url": attr.string(default = "https://d5c.dev", doc = "OpenJDK --with-vendor-url value."),
        "version_opt_prefix": attr.string(default = "d5-", doc = "Prefix before TIP_RELEASE for --with-version-opt."),
        "configure_flags": attr.string_list(doc = "Additional flags passed to OpenJDK configure."),
        "make_target": attr.string(default = "images", doc = "OpenJDK make target."),
        "image_dir": attr.string(
            default = "build/linux-x86_64-server-release/images/jdk",
            doc = "Relative path to the built JDK image directory.",
        ),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def jdk_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative OpenJDK toolchain build."""
    _jdk_toolchain_build(name = name, **manual_tags(kwargs))
