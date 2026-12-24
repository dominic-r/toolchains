"""Hash-pinned build toolchains and static build dependencies for d5toolchains.

Zero hardcoded versions, URLs, or SHA-256 digests live in this file:
- Self-hosted bootstrap toolchains (@tip_go, @tip_jdk, @tip_rust) are read directly
  from //:MANIFEST.json (auto-updated by the toolchains CI pipeline).
- Pinned upstream build dependencies (@wasi_sdk, @leptonica_src, @zig_llvm_src) are
  read directly from //targets:deps.json (auto-updated by tip-updater bump).
"""

def _host_platform(rctx):
    os_name = rctx.os.name
    arch = rctx.os.arch
    goos = "darwin" if os_name.startswith("mac") else os_name.split(" ")[0].lower()
    goarch = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(arch, arch)
    return goos + "_" + goarch

def _manifest_artifact(manifest, target, plat, required = True):
    entry = manifest.get("toolchains", {}).get(target, {})
    for art in entry.get("artifacts", []):
        if art.get("platform") == plat and art.get("url") and art.get("sha256"):
            return art["url"], art["sha256"]
    if required:
        fail("MANIFEST.json lacks %s artifact for platform %s" % (target, plat))
    return "", ""

def _tip_go_impl(rctx):
    rctx.download_and_extract(url = rctx.attr.url, sha256 = rctx.attr.sha256, stripPrefix = "go")
    rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

filegroup(
    name = "tree",
    srcs = glob(["**"], exclude = ["BUILD.bazel", "REPO.bazel"]),
)

exports_files(["VERSION"])
""")

_tip_go_repo = repository_rule(
    implementation = _tip_go_impl,
    attrs = {
        "url": attr.string(mandatory = True),
        "sha256": attr.string(mandatory = True),
    },
)

def _chmod_exec_paths(rctx, rel_paths):
    targets = []
    for rel in rel_paths:
        p = rctx.path(rel)
        if not p.exists:
            continue
        if p.is_dir:
            for entry in p.readdir():
                if not entry.is_dir:
                    targets.append(str(entry))
        else:
            targets.append(str(p))
    if not targets:
        return
    res = rctx.execute(["chmod", "+x", "--"] + targets)
    if res.return_code != 0:
        fail("chmod +x failed (%d): %s" % (res.return_code, res.stderr))

def _tip_jdk_impl(rctx):
    rctx.download_and_extract(url = rctx.attr.url, sha256 = rctx.attr.sha256, stripPrefix = "jdk")
    _chmod_exec_paths(rctx, ["bin", "lib/jspawnhelper"])
    rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

filegroup(
    name = "tree",
    srcs = glob(["**"], exclude = ["BUILD.bazel", "REPO.bazel"]),
)

exports_files(["release"])
""")

_tip_jdk_repo = repository_rule(
    implementation = _tip_jdk_impl,
    attrs = {
        "url": attr.string(mandatory = True),
        "sha256": attr.string(mandatory = True),
    },
)

def _tip_rust_impl(rctx):
    if not rctx.attr.url or not rctx.attr.sha256:
        rctx.file("info.bzl", "HAS_TIP_RUST = False\n")
        rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

exports_files(["info.bzl"])

filegroup(
    name = "tree",
    srcs = [],
)
""")
        return
    rctx.download_and_extract(url = rctx.attr.url, sha256 = rctx.attr.sha256, stripPrefix = "rust")
    rust_exec_dirs = ["bin"]
    rustlib = rctx.path("lib/rustlib")
    if rustlib.exists and rustlib.is_dir:
        for triple in rustlib.readdir():
            if triple.is_dir:
                rust_exec_dirs.append("lib/rustlib/%s/bin" % triple.basename)
    _chmod_exec_paths(rctx, rust_exec_dirs)
    rctx.file("info.bzl", "HAS_TIP_RUST = True\n")
    rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

exports_files(["info.bzl", "bin/rustc"])

filegroup(
    name = "tree",
    srcs = glob(["**"], exclude = ["BUILD.bazel", "REPO.bazel", "info.bzl"]),
)
""")

_tip_rust_repo = repository_rule(
    implementation = _tip_rust_impl,
    attrs = {
        "url": attr.string(),
        "sha256": attr.string(),
    },
)

def _tip_deps_impl(rctx):
    rctx.file("deps.bzl", "\n".join([
        "LEPTONICA_VER = %r" % rctx.attr.leptonica_ver,
        "WASI_SDK_TAG = %r" % rctx.attr.wasi_sdk_tag,
        "ZIG_LLVM_VER = %r" % rctx.attr.zig_llvm_ver,
        "",
    ]))
    rctx.file("BUILD.bazel", 'exports_files(["deps.bzl"])\n')

_tip_deps_repo = repository_rule(
    implementation = _tip_deps_impl,
    attrs = {
        "leptonica_ver": attr.string(mandatory = True),
        "wasi_sdk_tag": attr.string(mandatory = True),
        "zig_llvm_ver": attr.string(mandatory = True),
    },
)

_WASI_SDK_BUILD = """load("@@//bazel:wasi_sdk.bzl", "wasi_sdk_cc_config")
load("@rules_cc//cc/toolchains:cc_toolchain.bzl", "cc_toolchain")

package(default_visibility = ["//visibility:public"])

exports_files(["TAG"])

filegroup(
    name = "files",
    srcs = glob([
        "bin/clang*",
        "bin/llvm-*",
        "bin/lld",
        "bin/wasm-ld",
        "lib/clang/**",
        "lib/libLLVM*",
        "lib/libclang-cpp*",
        "share/wasi-sysroot/**",
    ]),
)

wasi_sdk_cc_config(
    name = "config",
    include_dirs = %r,
)

cc_toolchain(
    name = "cc",
    all_files = ":files",
    ar_files = ":files",
    compiler_files = ":files",
    dwp_files = ":files",
    linker_files = ":files",
    objcopy_files = ":files",
    strip_files = ":files",
    toolchain_config = ":config",
)

toolchain(
    name = "cc_toolchain",
    exec_compatible_with = %r,
    target_compatible_with = [
        "@platforms//os:wasi",
        "@platforms//cpu:wasm32",
        "@@//platforms:wasi_sdk",
    ],
    toolchain = ":cc",
    toolchain_type = "@bazel_tools//tools/cpp:toolchain_type",
)
"""

def _wasi_sdk_impl(rctx):
    plat = _host_platform(rctx)
    if plat != "linux_amd64":
        fail("wasi_sdk has no archive for host platform %s" % plat)
    rctx.download_and_extract(
        url = rctx.attr.url,
        sha256 = rctx.attr.sha256,
        stripPrefix = rctx.attr.strip_prefix,
    )
    rctx.file("TAG", rctx.attr.tag + "\n")

    clang_dirs = rctx.path("lib/clang").readdir()
    if len(clang_dirs) != 1:
        fail("wasi_sdk: expected one lib/clang/<version>, found %s" % clang_dirs)
    includes = [str(rctx.path("share/wasi-sysroot/include")), str(clang_dirs[0]) + "/include"]
    exec_compatible_with = [
        "@platforms//os:linux",
        "@platforms//cpu:x86_64",
    ]
    rctx.file("BUILD.bazel", _WASI_SDK_BUILD % (includes, exec_compatible_with))

_wasi_sdk_repo = repository_rule(
    implementation = _wasi_sdk_impl,
    attrs = {
        "tag": attr.string(mandatory = True),
        "url": attr.string(mandatory = True),
        "sha256": attr.string(mandatory = True),
        "strip_prefix": attr.string(mandatory = True),
    },
)

def _leptonica_impl(rctx):
    rctx.download_and_extract(
        url = rctx.attr.url,
        sha256 = rctx.attr.sha256,
        stripPrefix = rctx.attr.strip_prefix,
    )
    rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

filegroup(
    name = "srcs",
    srcs = glob(["**"], exclude = ["BUILD.bazel", "REPO.bazel"]),
)
""")

_leptonica_repo = repository_rule(
    implementation = _leptonica_impl,
    attrs = {
        "url": attr.string(mandatory = True),
        "sha256": attr.string(mandatory = True),
        "strip_prefix": attr.string(mandatory = True),
    },
)

def _zig_llvm_impl(rctx):
    rctx.download_and_extract(
        url = rctx.attr.url,
        sha256 = rctx.attr.sha256,
        stripPrefix = rctx.attr.strip_prefix,
    )
    rctx.file("BUILD.bazel", """package(default_visibility = ["//visibility:public"])

exports_files(["LICENSE.TXT"])

filegroup(
    name = "srcs",
    srcs = glob(
        [
            "LICENSE.TXT",
            "cmake/**",
            "llvm/**",
            "clang/**",
            "lld/**",
            "third-party/**",
        ],
        exclude = [
            "BUILD.bazel",
            "REPO.bazel",
            "**/test/**",
            "**/tests/**",
            "**/unittests/**",
            "**/docs/**",
            "**/examples/**",
            "**/benchmarks/**",
        ],
        allow_empty = True,
    ),
)
""")

_zig_llvm_repo = repository_rule(
    implementation = _zig_llvm_impl,
    attrs = {
        "url": attr.string(mandatory = True),
        "sha256": attr.string(mandatory = True),
        "strip_prefix": attr.string(mandatory = True),
    },
)

def _toolchains_impl(mctx):
    manifest = json.decode(mctx.read(Label("//:MANIFEST.json")))
    deps = json.decode(mctx.read(Label("//targets:deps.json")))
    go_url, go_sha = _manifest_artifact(manifest, "go", "linux_amd64")
    jdk_url, jdk_sha = _manifest_artifact(manifest, "jdk", "linux_amd64")
    rust_url, rust_sha = _manifest_artifact(manifest, "rust", "linux_amd64", required = False)
    _tip_go_repo(name = "tip_go", url = go_url, sha256 = go_sha)
    _tip_jdk_repo(name = "tip_jdk", url = jdk_url, sha256 = jdk_sha)
    _tip_rust_repo(name = "tip_rust", url = rust_url, sha256 = rust_sha)

    lep = deps["leptonica"]
    wasi = deps["wasi_sdk"]
    zllvm = deps["zig_llvm"]
    _tip_deps_repo(
        name = "tip_deps",
        leptonica_ver = lep["version"],
        wasi_sdk_tag = wasi["tag"],
        zig_llvm_ver = zllvm["version"],
    )
    _wasi_sdk_repo(
        name = "wasi_sdk",
        tag = wasi["tag"],
        url = wasi["url"],
        sha256 = wasi["sha256"],
        strip_prefix = wasi["strip_prefix"],
    )
    _leptonica_repo(
        name = "leptonica_src",
        url = lep["url"],
        sha256 = lep["sha256"],
        strip_prefix = lep["strip_prefix"],
    )
    _zig_llvm_repo(
        name = "zig_llvm_src",
        url = zllvm["url"],
        sha256 = zllvm["sha256"],
        strip_prefix = zllvm["strip_prefix"],
    )
    return mctx.extension_metadata(reproducible = True)

toolchains = module_extension(
    implementation = _toolchains_impl,
    doc = "Auto-updated build toolchains (MANIFEST.json) and pinned build dependencies (targets/deps.json).",
)
