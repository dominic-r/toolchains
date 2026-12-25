"""Go builds with the pinned @tip_go, native Local SSD cache reuse, and Google-style CL stamping."""

load("@tip_env//:env.bzl", "TIP_BUILD_CL", "TIP_BUILD_REV", "TIP_NATIVE_CACHE")

_GOOS = {"linux": "@platforms//os:linux"}
_GOARCH = {"amd64": "@platforms//cpu:x86_64"}

_GO_BUILD_SH = r"""set -euo pipefail
GOROOT="$(cd "$1" && pwd)"
SRC="$(cd "$2" && pwd)"
GOOS="$3"
GOARCH="$4"
LDFLAGS="$5"
CACHE_DIR="$6"
mkdir -p "$(dirname "$7")"
OUT="$(cd "$(dirname "$7")" && pwd)/$(basename "$7")"
PKG="$8"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/tip-go-build.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/src" "$WORK/home" "$WORK/gopath" "$WORK/tmp"
cp -RL "$SRC/." "$WORK/src/"
chmod -R u+w "$WORK/src"

if [ -n "$CACHE_DIR" ]; then
  mkdir -p "$CACHE_DIR/gocache" "$CACHE_DIR/gomodcache"
  GOCACHE="$(cd "$CACHE_DIR/gocache" && pwd)"
  GOMODCACHE="$(cd "$CACHE_DIR/gomodcache" && pwd)"
else
  mkdir -p "$WORK/gocache" "$WORK/gomodcache"
  GOCACHE="$WORK/gocache"
  GOMODCACHE="$WORK/gomodcache"
fi

export GOROOT GOOS GOARCH GOCACHE GOMODCACHE
export GOTOOLCHAIN=local GOENV=off GOFLAGS=-modcacherw CGO_ENABLED=0
export HOME="$WORK/home" GOPATH="$WORK/gopath" TMPDIR="$WORK/tmp"
cd "$WORK/src"
exec "$GOROOT/bin/go" build -trimpath "-ldflags=$LDFLAGS" -o "$OUT" "$PKG"
"""

_GO_MAKE_SH = r"""set -euo pipefail
BOOTSTRAP="$(cd "$1" && pwd)"
SRC="$(cd "$2" && pwd)"
VERSION="$3"
GOEXPERIMENT="$4"
CL="$5"
REV="$6"
CACHE_DIR="$7"
TARGET_GOOS="$8"
TARGET_GOARCH="$9"
mkdir -p "${10}"
OUT="$(cd "${10}" && pwd)"

cp -RL "$SRC/." "$OUT/"
chmod -R u+w "$OUT"
rm -f "$OUT/BUILD.bazel" "$OUT/BUILD" "$OUT/WORKSPACE" "$OUT/commit.bzl"

if [ "$VERSION" = "go-dev" ]; then
  N="$(sed -n 's/^const Version = \([0-9][0-9]*\)$/\1/p' "$OUT/src/internal/goversion/goversion.go" | head -n 1)"
  [ -n "$N" ] || { echo "tip go-make: missing const Version in goversion.go" >&2; exit 1; }
  VERSION="go1.${N}.99-d5.dev"
fi
printf '%s\n' "$VERSION" > "$OUT/VERSION"
printf 'version=%s\ncl=%s\nrev=%s\n' "$VERSION" "$CL" "$REV" > "$OUT/D5_BUILD_STAMP"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/tip-go-make.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/home" "$WORK/gopath" "$WORK/tmp"
if [ -n "$CACHE_DIR" ]; then
  mkdir -p "$CACHE_DIR/gocache" "$CACHE_DIR/gomodcache"
  GOCACHE="$(cd "$CACHE_DIR/gocache" && pwd)"
  GOMODCACHE="$(cd "$CACHE_DIR/gomodcache" && pwd)"
else
  mkdir -p "$WORK/gocache" "$WORK/gomodcache"
  GOCACHE="$WORK/gocache"
  GOMODCACHE="$WORK/gomodcache"
fi

export GOROOT="$OUT" GOROOT_BOOTSTRAP="$BOOTSTRAP" GOTOOLCHAIN=local GOENV=off GOFLAGS= CGO_ENABLED=0
export GOCACHE GOMODCACHE HOME="$WORK/home" GOPATH="$WORK/gopath" TMPDIR="$WORK/tmp"
export PATH="$OUT/bin:/usr/local/bin:/usr/bin:/bin"

cd "$OUT/src"
DIST="$OUT/src/cmd/dist/dist"
GOROOT="$BOOTSTRAP" GO111MODULE=off GOOS= GOARCH= GOEXPERIMENT= GOWASM= \
  "$BOOTSTRAP/bin/go" build -o "$DIST" ./cmd/dist
GOEXPERIMENT="$GOEXPERIMENT" "$DIST" bootstrap -a
rm -f "$DIST"
"$OUT/bin/go" version

HOST_GOOS="$("$OUT/bin/go" env GOHOSTOS)"
HOST_GOARCH="$("$OUT/bin/go" env GOHOSTARCH)"
PLATFORM="${TARGET_GOOS}_${TARGET_GOARCH}"
if [ "$TARGET_GOOS" != "$HOST_GOOS" ] || [ "$TARGET_GOARCH" != "$HOST_GOARCH" ]; then
  GOOS="$TARGET_GOOS" GOARCH="$TARGET_GOARCH" "$OUT/bin/go" install cmd
  mv "$OUT/bin/$PLATFORM"/* "$OUT/bin/"
fi
for e in "$OUT/bin"/*_*; do
  [ -e "$e" ] || continue
  rm -rf "$e"
done
for e in "$OUT/pkg/tool"/*_*; do
  [ -e "$e" ] || continue
  if [ "$(basename "$e")" != "$PLATFORM" ]; then rm -rf "$e"; fi
done
"""

def _platform_value(ctx, values, kind):
    for value in values:
        if ctx.target_platform_has_constraint(getattr(ctx.attr, "_%s_%s" % (kind, value))[platform_common.ConstraintValueInfo]):
            return value
    fail("%s: no %s for the target platform; d5toolchains builds Go for %s" % (ctx.label, kind, sorted(values)))

def _go_platform(ctx):
    return _platform_value(ctx, _GOOS, "goos"), _platform_value(ctx, _GOARCH, "goarch")

_PLATFORM_ATTRS = {
    "_%s_%s" % (kind, value): attr.label(default = constraint)
    for kind, values in [("goos", _GOOS), ("goarch", _GOARCH)]
    for value, constraint in values.items()
}

_SDK_ATTRS = {
    "_go_sdk": attr.label(default = "@tip_go//:tree", cfg = "exec"),
    "_go_version": attr.label(default = "@tip_go//:VERSION", allow_single_file = True, cfg = "exec"),
}

def _tip_go_binary_impl(ctx):
    goos, goarch = _go_platform(ctx)
    out = ctx.actions.declare_file(ctx.attr.out)
    ldflags = " ".join(["-s", "-w"] + ["-X=%s=%s" % kv for kv in ctx.attr.x_defs.items()])
    args = ctx.actions.args()
    args.add_all([
        ctx.file._go_version.dirname,
        ctx.file.go_mod.dirname,
        goos,
        goarch,
        ldflags,
        TIP_NATIVE_CACHE,
        out.path,
        ctx.attr.package,
    ])
    exec_reqs = {"requires-network": "1"}
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"
    ctx.actions.run_shell(
        command = _GO_BUILD_SH,
        arguments = [args],
        inputs = depset([ctx.file.go_mod, ctx.file._go_version], transitive = [
            ctx.attr.srcs[DefaultInfo].files,
            ctx.attr._go_sdk[DefaultInfo].files,
        ]),
        outputs = [out],
        execution_requirements = exec_reqs,
        mnemonic = "GoBuild",
        progress_message = "Building %%{label} for %s/%s" % (goos, goarch),
    )
    return [DefaultInfo(files = depset([out]))]

_tip_go_binary = rule(
    implementation = _tip_go_binary_impl,
    attrs = {
        "srcs": attr.label(mandatory = True, doc = "Every file of the module."),
        "go_mod": attr.label(mandatory = True, allow_single_file = True, doc = "The module's go.mod."),
        "package": attr.string(mandatory = True, doc = "The package to build, relative to go_mod."),
        "out": attr.string(mandatory = True, doc = "Output executable basename."),
        "x_defs": attr.string_dict(doc = "-X ldflags stamps, import path.name to value."),
    } | _PLATFORM_ATTRS | _SDK_ATTRS,
)

def tip_go_binary(name, **kwargs):
    """Manual-tagged `go build -trimpath -ldflags "-s -w -X ..."` with cgo off and optional native Go cache."""
    _tip_go_binary(name = name, tags = ["manual"], **kwargs)

def _tip_go_toolchain_impl(ctx):
    goos, goarch = _go_platform(ctx)
    out = ctx.actions.declare_directory(ctx.label.name + "/go")
    args = ctx.actions.args()
    args.add_all([
        ctx.file._go_version.dirname,
        ctx.file.root_file.dirname,
        ctx.attr.version,
        ctx.attr.goexperiment,
        TIP_BUILD_CL,
        TIP_BUILD_REV,
        TIP_NATIVE_CACHE,
        goos,
        goarch,
        out.path,
    ])
    exec_reqs = {"no-remote-cache": "1"}
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"
    ctx.actions.run_shell(
        command = _GO_MAKE_SH,
        arguments = [args],
        inputs = depset([ctx.file.root_file, ctx.file._go_version], transitive = [
            ctx.attr.srcs[DefaultInfo].files,
            ctx.attr._go_sdk[DefaultInfo].files,
        ]),
        outputs = [out],
        execution_requirements = exec_reqs,
        mnemonic = "GoMake",
        progress_message = "Building Go %s for %s/%s" % (ctx.attr.version, goos, goarch),
    )
    return [DefaultInfo(files = depset([out]))]

_tip_go_toolchain = rule(
    implementation = _tip_go_toolchain_impl,
    attrs = {
        "srcs": attr.label(mandatory = True, doc = "Every file of the Go source tree."),
        "root_file": attr.label(mandatory = True, allow_single_file = True, doc = "A file at the tree's root."),
        "version": attr.string(mandatory = True, doc = "VERSION file contents; go-dev for a local build."),
        "goexperiment": attr.string(doc = "GOEXPERIMENT enabled by default."),
    } | _PLATFORM_ATTRS | _SDK_ATTRS,
)

def tip_go_toolchain(name, **kwargs):
    """Manual-tagged Go toolchain compiled from source with cgo off and CL-stamped VERSION metadata."""
    _tip_go_toolchain(name = name, tags = ["manual", "no-remote-cache"], **kwargs)
