"""Declarative Starlark rule for nested Bazel deploy-JAR builds (Copybara)."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _copybara_toolchain_build_impl(ctx):
    spec = {
        "mode": "nested_bazel",
        "bazel_target": ctx.attr.bazel_target,
        "stage_bazel_files": ctx.attr.stage_bazel_files,
        "stage_src_files": ctx.attr.stage_src_files,
    }
    return run_native_spec(ctx, spec)

_copybara_toolchain_build = rule(
    implementation = _copybara_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "CopybaraBuild",
        include_jdk = True,
        include_network = True,
    ) | {
        "bazel_target": attr.string(mandatory = True, doc = "Bazel target built inside the upstream source tree."),
        "stage_bazel_files": attr.string_dict(mandatory = True, doc = "bazel-bin relpath -> staged 0644 file relpath."),
        "stage_src_files": attr.string_dict(doc = "Source-tree relpath -> staged 0644 file relpath."),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def copybara_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative nested-Bazel deploy-JAR build."""
    _copybara_toolchain_build(name = name, **manual_tags(kwargs))
