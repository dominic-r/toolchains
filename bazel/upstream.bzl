"""Upstream source repositories and Google-style CL/release stamp overrides for d5toolchains.

Locally, each upstream source comes from targets/sources.json and targets/lean/{version,sha256.json}.
In CI, the toolchains runner passes --repo_env=TIP_TARGET=<name> --repo_env=TIP_VERSION=<version>
--repo_env=TIP_RELEASE=<rYYYYMMDD.N> --repo_env=TIP_BUILD_CL=<cl/N> --repo_env=TIP_BUILD_REV=<sha>
--repo_env=TIP_UPSTREAM_SHA=<sha> (and optional --repo_env=TIP_UPSTREAM_SHA256=<sha256>).
"""

def _tip_env_impl(rctx):
    rctx.file(
        "env.bzl",
        "\n".join([
            "TIP_VERSION = %r" % rctx.getenv("TIP_VERSION", "dev"),
            "TIP_RELEASE = %r" % rctx.getenv("TIP_RELEASE", "r00000000.0"),
            "TIP_BUILD_CL = %r" % rctx.getenv("TIP_BUILD_CL", "local"),
            "TIP_BUILD_REV = %r" % rctx.getenv("TIP_BUILD_REV", "dirty"),
            "TIP_NATIVE_CACHE = %r" % rctx.getenv("TIP_NATIVE_CACHE", ""),
            "",
        ]),
    )
    rctx.file("BUILD.bazel", 'exports_files(["env.bzl"])\n')

_tip_env_repo = repository_rule(
    implementation = _tip_env_impl,
    environ = [
        "TIP_VERSION",
        "TIP_RELEASE",
        "TIP_BUILD_CL",
        "TIP_BUILD_REV",
        "TIP_NATIVE_CACHE",
    ],
)

_UPSTREAM_BUILD_FILES = ["BUILD", "BUILD.bazel", "WORKSPACE", "WORKSPACE.bazel", "MODULE.bazel", "REPO.bazel"]

_HEX_CHARS = "0123456789abcdef"

def _is_lower_hex(s, length):
    if len(s) != length:
        return False
    for i in range(length):
        if s[i] not in _HEX_CHARS:
            return False
    return True

def _upstream_tree_impl(rctx):
    sha = rctx.attr.default_sha
    sha256 = rctx.attr.default_sha256
    if rctx.getenv("TIP_TARGET", "") == rctx.attr.target:
        override_sha = rctx.getenv("TIP_UPSTREAM_SHA", "").strip()
        if override_sha:
            if not _is_lower_hex(override_sha, 40):
                fail("TIP_UPSTREAM_SHA for %s must be a 40-char lowercase hex commit SHA, got %r" % (rctx.attr.target, override_sha))
            override_sha256 = rctx.getenv("TIP_UPSTREAM_SHA256", "").strip()
            if not _is_lower_hex(override_sha256, 64):
                fail("TIP_UPSTREAM_SHA256 for %s must be a 64-char lowercase hex digest when overriding TIP_UPSTREAM_SHA" % rctx.attr.target)
            sha = override_sha
            sha256 = override_sha256
    if not _is_lower_hex(sha, 40):
        fail("%s has invalid commit SHA %r (want 40 lowercase hex chars)" % (rctx.attr.repo, sha))
    if not _is_lower_hex(sha256, 64):
        fail("%s at %s lacks a valid 64-char hex sha256 in targets/sources.json (or TIP_UPSTREAM_SHA256)" % (rctx.attr.repo, sha))
    if rctx.attr.preserve_archive:
        rctx.download(
            url = "https://github.com/%s/archive/%s.tar.gz" % (rctx.attr.repo, sha),
            output = "upstream.tar.gz",
            sha256 = sha256,
        )
        rctx.file("commit.bzl", "COMMIT = %r\n" % sha)
        rctx.symlink(rctx.attr.build_file, "BUILD.bazel")
        return
    dl_kwargs = {
        "url": "https://github.com/%s/archive/%s.tar.gz" % (rctx.attr.repo, sha),
        "stripPrefix": "%s-%s" % (rctx.attr.repo.split("/")[1], sha),
        "sha256": sha256,
    }
    rctx.download_and_extract(**dl_kwargs)
    for path in rctx.attr.delete:
        if not rctx.delete(path):
            fail("%s at %s has no %s; drop it from targets/sources.json" % (rctx.attr.repo, sha, path))

    dirs = [rctx.path(".")]
    for _ in range(1000000):
        if not dirs:
            break
        for p in dirs.pop().readdir():
            if p.is_dir:
                dirs.append(p)
            elif p.basename in _UPSTREAM_BUILD_FILES:
                rctx.delete(p)
    for patch in rctx.attr.patches:
        rctx.patch(patch, strip = 1)
    rctx.file("commit.bzl", "COMMIT = %r\n" % sha)
    rctx.symlink(rctx.attr.build_file, "BUILD.bazel")

_upstream_tree_repo = repository_rule(
    implementation = _upstream_tree_impl,
    attrs = {
        "target": attr.string(mandatory = True),
        "repo": attr.string(mandatory = True),
        "default_sha": attr.string(mandatory = True),
        "default_sha256": attr.string(),
        "build_file": attr.label(mandatory = True, allow_single_file = True),
        "patches": attr.label_list(allow_files = [".patch"]),
        "delete": attr.string_list(),
        "preserve_archive": attr.bool(default = False),
    },
    environ = ["TIP_TARGET", "TIP_UPSTREAM_SHA", "TIP_UPSTREAM_SHA256"],
)

_LEAN_ASSETS = {
    "linux_amd64": "linux",
}

def _lean_release_impl(rctx):
    sha256 = rctx.attr.sha256
    resolved = rctx.getenv("TIP_LEAN_SHA256S", "")
    if resolved:
        sha256 = json.decode(resolved).get(rctx.attr.asset, "")
        if not sha256:
            fail("TIP_LEAN_SHA256S has no %s" % rctx.attr.asset)
    if not _is_lower_hex(sha256, 64):
        fail("targets/lean/sha256.json has no valid 64-char hex sha256 for %s; run tip-updater bump" % rctx.attr.asset)
    rctx.download_and_extract(
        url = "https://github.com/leanprover/lean4/releases/download/%s/%s" % (rctx.attr.tag, rctx.attr.asset),
        sha256 = sha256,
        stripPrefix = rctx.attr.asset.removesuffix(".tar.zst"),
    )
    rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

filegroup(
    name = "files",
    srcs = [
        ":bin",
        ":data",
    ],
)

filegroup(
    name = "bin",
    srcs = glob(["bin/**"]),
)

filegroup(
    name = "data",
    srcs = glob(["**"], exclude = ["bin/**", "BUILD.bazel", "REPO.bazel"]),
)

exports_files(["bin/lake"])
""")

_lean_release_repo = repository_rule(
    implementation = _lean_release_impl,
    attrs = {
        "tag": attr.string(mandatory = True),
        "asset": attr.string(mandatory = True),
        "sha256": attr.string(),
    },
    environ = ["TIP_LEAN_SHA256S"],
)

def _lean_repos(mctx):
    tag = mctx.read(Label("//targets/lean:version")).strip()
    pins = json.decode(mctx.read(Label("//targets/lean:sha256.json")))
    for plat, suffix in _LEAN_ASSETS.items():
        asset = "lean-%s-%s.tar.zst" % (tag.removeprefix("v"), suffix)
        _lean_release_repo(name = "upstream_lean_" + plat, tag = tag, asset = asset, sha256 = pins.get(asset, ""))

def _repo_name(target):
    return "upstream_" + target.replace("-", "_").replace(".", "_")

def _upstream_impl(mctx):
    _tip_env_repo(name = "tip_env")
    sources = json.decode(mctx.read(Label("//targets:sources.json")))
    for name, info in sorted(sources.items()):
        _upstream_tree_repo(
            name = _repo_name(name),
            target = name,
            repo = info["repo"],
            default_sha = info["sha"],
            default_sha256 = info.get("sha256", ""),
            build_file = Label("//targets/%s:upstream.BUILD" % name),
            patches = [Label("//targets/%s:%s" % (name, f)) for f in info.get("patches", [])],
            delete = info.get("delete", []),
            preserve_archive = (name == "copybara"),
        )
    _lean_repos(mctx)
    return mctx.extension_metadata(reproducible = True)

upstream = module_extension(
    implementation = _upstream_impl,
    doc = "Provides @tip_env, @upstream_<target> for active targets, and @upstream_lean_<platform>.",
)
