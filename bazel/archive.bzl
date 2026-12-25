"""tip_archive: manual-tagged release tarballs for //platforms, validated by `tip check`; tip_smoke tests them.

Every archive target is tagged `manual` (zero default-build bloat) and `no-remote-cache` (keeps
remote build caches free of giant packaged tarballs) and embeds TOOLCHAIN_MANIFEST.json with
rYYYYMMDD.N, Gerrit CL, and monorepo commit metadata.
"""

load("@bazel_skylib//rules:native_binary.bzl", "native_test")
load("@bazel_skylib//rules:write_file.bzl", "write_file")
load("@rules_cc//cc/common:cc_info.bzl", "CcInfo")
load("@rules_pkg//pkg:mappings.bzl", "pkg_attributes", "pkg_files")
load("@rules_pkg//pkg:providers.bzl", "PackageFilesInfo")
load("@rules_pkg//pkg:tar.bzl", "pkg_tar")
load("//bazel:stamp.bzl", "stamped_version", "toolchain_manifest")

_PLATFORMS = ["linux_amd64"]
_WASM = "wasi_wasm32"
_CHECK_FLAGS = ["comment", "glibc"]

def _platform_transition_impl(_settings, attr):
    return {
        "//command_line_option:platforms": [str(attr.platform)],
        "//command_line_option:compilation_mode": "opt",
    }

_platform_transition = transition(
    implementation = _platform_transition_impl,
    inputs = [],
    outputs = ["//command_line_option:platforms", "//command_line_option:compilation_mode"],
)

def _tip_archive_impl(ctx):
    tarball = ctx.actions.declare_file(ctx.label.name + ".tar.gz")
    ctx.actions.symlink(output = tarball, target_file = ctx.files.tar[0])
    if not ctx.attr.comment and not ctx.attr.glibc:
        return [DefaultInfo(files = depset([tarball]))]

    stage = ctx.label.name + "_check"
    staged = []
    for src in ctx.attr.srcs:
        if PackageFilesInfo in src:
            files = src[PackageFilesInfo].dest_src_map.items()
        else:
            files = [(f.basename, f) for f in src[DefaultInfo].files.to_list()]
        for dest, f in files:
            declare = ctx.actions.declare_directory if f.is_directory else ctx.actions.declare_file
            link = declare(stage + "/" + dest)
            ctx.actions.symlink(output = link, target_file = f)
            staged.append(link)

    checked = ctx.actions.declare_file(stage + ".ok")
    ctx.actions.run(
        executable = ctx.executable._tip,
        inputs = staged,
        outputs = [checked],
        arguments = [
            "check",
            "--comment=" + ctx.attr.comment,
            "--glibc=" + ctx.attr.glibc,
            "--shipped-root=" + checked.dirname + "/" + stage,
            "--stamp=" + checked.path,
        ] + ["%s/%s/%s" % (checked.dirname, stage, d) for d in ctx.attr.check_dirs],
        mnemonic = "TipCheck",
        progress_message = "Checking %{label}",
    )

    return [
        DefaultInfo(files = depset([tarball])),
        OutputGroupInfo(_validation = depset([checked])),
    ]

_tip_archive = rule(
    implementation = _tip_archive_impl,
    attrs = {
        "platform": attr.label(mandatory = True),
        "tar": attr.label(mandatory = True, allow_single_file = True, cfg = _platform_transition),
        "srcs": attr.label_list(mandatory = True, cfg = _platform_transition),
        "comment": attr.string(),
        "glibc": attr.string(),
        "check_dirs": attr.string_list(default = ["."]),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    },
)

def tip_version(name):
    """Returns the version being built: TIP_VERSION in CI, `<name>-d5-dev` locally."""
    return stamped_version(name)

def tip_archive(name, srcs, check, check_dirs = None, package_dir = None, platforms = {}, wasm = False, upstream_ref = "", manifest_prefix = ""):
    """Declares manual-tagged `:<os>_<arch>` (or `:wasi_wasm32`) release tarballs with TOOLCHAIN_MANIFEST.json."""
    unknown = [k for k in check if k not in _CHECK_FLAGS]
    if unknown:
        fail("tip_archive: unknown check keys %s; use %s" % (unknown, _CHECK_FLAGS))
    unknown = [k for k in platforms if k not in _PLATFORMS]
    if unknown:
        fail("tip_archive: unknown platforms %s; use %s" % (unknown, _PLATFORMS))
    if wasm and platforms:
        fail("tip_archive: wasm = True builds only //platforms:wasi_wasm32; drop platforms")
    version = tip_version(name)

    manifest_file = name + "_manifest_json"
    manifest_pkg = name + "_manifest_pkg"
    toolchain_manifest(name = manifest_file, target = name, upstream_ref = upstream_ref)
    pkg_files(
        name = manifest_pkg,
        srcs = [":" + manifest_file],
        attributes = pkg_attributes(mode = "0644"),
        prefix = manifest_prefix,
        tags = ["manual"],
    )
    archive_srcs = list(srcs) + [":" + manifest_pkg]

    for plat in [_WASM] if wasm else _PLATFORMS:
        os_name, arch = plat.split("_")
        tar = "%s_%s_tar" % (name, plat)
        platform = platforms.get(plat, "//platforms:" + plat)
        pkg_tar(
            name = tar,
            srcs = archive_srcs,
            extension = "tar.gz",
            package_dir = package_dir if package_dir != None else "%s.%s-%s" % (version, os_name, arch),
            tags = ["manual", "no-remote-cache"],
        )
        _tip_archive(
            name = plat,
            platform = platform,
            tar = ":" + tar,
            srcs = srcs,
            check_dirs = check_dirs,
            tags = ["manual", "no-remote-cache"],
            visibility = ["//visibility:public"],
            **check
        )

def tip_smoke(name, checks, archive = None):
    """Declares a manual-tagged smoke test running `tip smoke` on the host's archive from tip_archive."""
    spec = name + "_checks"
    if type(checks) == "dict":
        content = select({k: [json.encode(v)] for k, v in checks.items()})
    else:
        content = [json.encode(checks)]
    write_file(
        name = spec,
        out = spec + ".json",
        content = content,
        tags = ["manual"],
    )
    host = {"//conditions:default": archive} if archive else {"//bazel:" + p: ":" + p for p in _PLATFORMS}
    native_test(
        name = name,
        src = "//tools/tip",
        data = [":" + spec] + select({k: [v] for k, v in host.items()}),
        args = select({k: ["smoke", "$(rootpath %s)" % v, "$(rootpath :%s)" % spec] for k, v in host.items()}),
        tags = ["manual"],
    )

def _platform_tree_impl(ctx):
    return [DefaultInfo(files = ctx.attr.src[0][DefaultInfo].files)]

platform_tree = rule(
    implementation = _platform_tree_impl,
    doc = "Re-exports a build output directory transitioned to a target platform.",
    attrs = {
        "src": attr.label(mandatory = True, cfg = _platform_transition),
        "platform": attr.label(mandatory = True),
    },
)

def _cc_public_headers_impl(ctx):
    return [DefaultInfo(files = depset([
        f
        for dep in ctx.attr.deps
        for f in dep[CcInfo].compilation_context.direct_public_headers
        if "/_virtual_includes/" not in f.path
    ]))]

cc_public_headers = rule(
    implementation = _cc_public_headers_impl,
    doc = "The direct public `hdrs` of each cc_library in `deps`, deduplicated against _virtual_includes.",
    attrs = {"deps": attr.label_list(mandatory = True, providers = [CcInfo])},
)
