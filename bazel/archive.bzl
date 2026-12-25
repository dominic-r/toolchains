"""tip_archive: manual-tagged release tarballs for //platforms, validated by `tip check`; tip_smoke tests them.

Every archive target is tagged `manual` (zero default-build bloat) and `no-remote-cache` (keeps
remote build caches free of giant packaged tarballs) and embeds TOOLCHAIN_MANIFEST.json with
rYYYYMMDD.N, Gerrit CL, and monorepo commit metadata.
"""

load("@bazel_skylib//lib:shell.bzl", "shell")
load("@rules_cc//cc/common:cc_info.bzl", "CcInfo")
load("@rules_pkg//pkg:mappings.bzl", "pkg_attributes", "pkg_files")
load("@rules_pkg//pkg:providers.bzl", "PackageFilesInfo")
load("@rules_pkg//pkg:tar.bzl", "pkg_tar")
load("//bazel:stamp.bzl", "stamped_version", "toolchain_manifest")

_PLATFORMS = ["linux_amd64"]
_WASM = "wasi_wasm32"
_CHECK_FLAGS = ["comment", "glibc"]

_SMOKE_BODY = r"""WORK="$(mktemp -d "${TMPDIR:-/tmp}/tip-smoke.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
TREE="$WORK/tree"
mkdir -p "$TREE" "$WORK/home" "$WORK/tmp"
if tar -tzf "$ARCHIVE" | grep -Eq '(^/|^\.\.$|^\.\./|/\.\.$|/\.\./)'; then
  echo "tip smoke: unsafe tar path in $ARCHIVE" >&2
  exit 1
fi
tar -xzf "$ARCHIVE" --no-same-owner --strip-components=1 -C "$TREE"
REAL_TREE="$(cd "$TREE" && pwd -P)"

check_confined() {
  local rel="$1"
  case "$rel" in
    ""|/*|..|../*|*/..|*/../*) echo "tip smoke: unsafe path $rel" >&2; exit 1 ;;
  esac
  [ -e "$TREE/$rel" ] || { echo "tip smoke: missing $rel" >&2; exit 1; }
  local rp
  rp="$(realpath -e "$TREE/$rel")"
  case "$rp" in
    "$REAL_TREE"|"$REAL_TREE"/*) ;;
    *) echo "tip smoke: $rel escapes archive root ($rp)" >&2; exit 1 ;;
  esac
  printf '%s' "$rp"
}

trim_ws() {
  local s
  s="$(cat)"
  s="${s#"${s%%[![:space:]]*}"}"
  s="${s%"${s##*[![:space:]]}"}"
  printf '%s' "$s"
}

check_run() {
  local mode="$1" expected="$2" bin_rel="$3"
  shift 3
  local bin_path
  bin_path="$(check_confined "$bin_rel")"
  [ -f "$bin_path" ] && [ -x "$bin_path" ] || { echo "tip smoke: $bin_rel is not an executable file" >&2; exit 1; }
  local out="$WORK/stdout" err="$WORK/stderr"
  if ! (cd "$TREE" && env -i PATH=/usr/local/bin:/usr/bin:/bin HOME="$WORK/home" TMPDIR="$WORK/tmp" timeout 120 "$bin_path" "$@" >"$out" 2>"$err"); then
    echo "tip smoke: $bin_rel $* failed:" >&2
    head -c 65536 "$out" "$err" >&2 || true
    exit 1
  fi
  case "$mode" in
    stdout)
      local got want
      got="$(trim_ws < "$out")"
      want="$(printf '%s' "$expected" | trim_ws)"
      [ "$got" = "$want" ] || { echo "tip smoke: $bin_rel stdout '$got', want '$want'" >&2; exit 1; }
      ;;
    stdout_file)
      local exp_path got want
      exp_path="$(check_confined "$expected")"
      got="$(trim_ws < "$out")"
      want="$(trim_ws < "$exp_path")"
      [ "$got" = "$want" ] || { echo "tip smoke: $bin_rel stdout '$got', want '$want' from $expected" >&2; exit 1; }
      ;;
    contains)
      if ! grep -Fq -- "$expected" "$out" "$err"; then
        echo "tip smoke: $bin_rel output missing '$expected':" >&2
        head -c 65536 "$out" "$err" >&2 || true
        exit 1
      fi
      ;;
  esac
}
"""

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
    """Returns the version being built: TIP_VERSION in CI, `<name>-dev` locally."""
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

def _smoke_check_lines(checks):
    lines = []
    for c in checks:
        if "file" in c:
            lines.append("check_confined %s >/dev/null" % shell.quote(c["file"]))
        elif "wasm" in c:
            args = [
                '"$TIP_BIN"',
                "wasm",
                shell.quote("--exports=" + ",".join(c.get("exports", []))),
                shell.quote("--imports=" + ",".join(c.get("imports", []))),
                '"$(check_confined %s)"' % shell.quote(c["wasm"]),
            ]
            lines.append(" ".join(args))
        elif "run" in c:
            if "stdout" in c:
                mode, exp = "stdout", c["stdout"]
            elif "stdout_file" in c:
                mode, exp = "stdout_file", c["stdout_file"]
            elif "contains" in c:
                mode, exp = "contains", c["contains"]
            else:
                fail("tip_smoke: run check requires stdout, stdout_file, or contains: %r" % c)
            parts = ["check_run", shell.quote(mode), shell.quote(exp)] + [shell.quote(a) for a in c["run"]]
            lines.append(" ".join(parts))
        else:
            fail("tip_smoke: check requires file, run, or wasm: %r" % c)
    return lines

def _tip_smoke_test_impl(ctx):
    checks = json.decode(ctx.attr.checks_json)
    if not checks:
        fail("tip_smoke: checks must not be empty")
    has_wasm = any(["wasm" in c for c in checks])
    tip_path = ctx.executable._tip.short_path if has_wasm else ""
    script = "#!/usr/bin/env bash\nset -euo pipefail\nARCHIVE=%s\nTIP_BIN=%s\n" % (
        shell.quote(ctx.file.archive.short_path),
        shell.quote(tip_path),
    ) + _SMOKE_BODY + "\n".join(_smoke_check_lines(checks)) + "\n"

    runner = ctx.actions.declare_file(ctx.label.name + ".sh")
    ctx.actions.write(output = runner, content = script, is_executable = True)
    runfiles_list = [ctx.file.archive]
    if has_wasm:
        runfiles_list.append(ctx.executable._tip)
    return [DefaultInfo(executable = runner, runfiles = ctx.runfiles(files = runfiles_list))]

_tip_smoke_test = rule(
    implementation = _tip_smoke_test_impl,
    test = True,
    attrs = {
        "archive": attr.label(mandatory = True, allow_single_file = True),
        "checks_json": attr.string(mandatory = True),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    },
)

def tip_smoke(name, checks, archive = None):
    """Declares a manual-tagged Starlark smoke test unpacking and verifying a tip_archive tarball."""
    checks_json = select({k: json.encode(v) for k, v in checks.items()}) if type(checks) == "dict" else json.encode(checks)
    arch = archive if archive else select({"//bazel:" + p: ":" + p for p in _PLATFORMS})
    _tip_smoke_test(name = name, archive = arch, checks_json = checks_json, tags = ["manual"])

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
