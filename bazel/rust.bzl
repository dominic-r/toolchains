"""Declarative Starlark Rust/Cargo release build rule using self-hosted @tip_rust."""

load("@tip_env//:env.bzl", "TIP_BUILD_CL", "TIP_BUILD_REV", "TIP_NATIVE_CACHE", "TIP_RELEASE")
load("@tip_rust//:info.bzl", "HAS_TIP_RUST")

_CARGO_BUILD_SH = r"""set -euo pipefail
SRC="$(cd "$1" && pwd)"
PKG="$2"
BINS_CSV="$3"
OUTS_CSV="$4"
CACHE_DIR="$5"
RUST_ROOT="$6"
export D5_TOOLCHAIN_VENDOR="d5-internal"
export D5_TOOLCHAIN_RELEASE="$7"
export D5_TOOLCHAIN_CL="$8"
export D5_TOOLCHAIN_REV="$9"
export CARGO_TERM_COLOR="never"
shift 9

WORK="$(mktemp -d "${TMPDIR:-/tmp}/d5-cargo-target.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

if [ -n "$CACHE_DIR" ]; then
  mkdir -p "$CACHE_DIR/cargo" "$CACHE_DIR/sccache"
  export CARGO_HOME="$(cd "$CACHE_DIR/cargo" && pwd)"
  export SCCACHE_DIR="$(cd "$CACHE_DIR/sccache" && pwd)"
  if SC="$(command -v sccache 2>/dev/null)"; then
    export RUSTC_WRAPPER="$SC"
  fi
fi

CARGO_BIN="cargo"
if [ -n "$RUST_ROOT" ]; then
  ABS_RUST="$(cd "$RUST_ROOT" && pwd)"
  export PATH="$ABS_RUST/bin:${PATH:-/usr/local/bin:/usr/bin:/bin}"
  export RUSTC="$ABS_RUST/bin/rustc"
  export CARGO="$ABS_RUST/bin/cargo"
  CARGO_BIN="$ABS_RUST/bin/cargo"
  export LD_LIBRARY_PATH="$ABS_RUST/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
fi

ARGS=(build --release --locked --target-dir "$WORK")
if [ -n "$PKG" ]; then
  ARGS+=(--package "$PKG")
fi
IFS=',' read -r -a BINS <<< "$BINS_CSV"
IFS=',' read -r -a OUTS <<< "$OUTS_CSV"
for b in "${BINS[@]}"; do
  ARGS+=(--bin "$b")
done
ARGS+=("$@")

(cd "$SRC" && "$CARGO_BIN" "${ARGS[@]}")
for i in "${!BINS[@]}"; do
  install -Dm 0755 "$WORK/release/${BINS[$i]}" "${OUTS[$i]}"
done
"""

def _tip_cargo_binary_impl(ctx):
    outs = [ctx.actions.declare_file(name) for name in ctx.attr.bins]
    rust_root = ""
    tool_sets = []
    if ctx.file._rust_bin != None:
        rust_root = ctx.file._rust_bin.dirname.removesuffix("/bin")
        tool_sets.append(depset([ctx.file._rust_bin]))
        tool_sets.append(ctx.attr._rust_tree[DefaultInfo].files)

    args = ctx.actions.args()
    args.add_all([
        ctx.file.cargo_toml.dirname,
        ctx.attr.package,
        ",".join(ctx.attr.bins),
        ",".join([o.path for o in outs]),
        TIP_NATIVE_CACHE,
        rust_root,
        TIP_RELEASE,
        TIP_BUILD_CL,
        TIP_BUILD_REV,
    ])
    args.add_all(ctx.attr.cargo_flags)

    exec_reqs = {"requires-network": "1"}
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"
    ctx.actions.run_shell(
        command = _CARGO_BUILD_SH,
        arguments = [args],
        inputs = depset([ctx.file.cargo_toml], transitive = [ctx.attr.srcs[DefaultInfo].files]),
        tools = depset(transitive = tool_sets),
        outputs = outs,
        use_default_shell_env = True,
        execution_requirements = exec_reqs,
        mnemonic = "CargoBuild",
        progress_message = "Building Rust binaries %{label} (linux/amd64, d5-internal)",
    )
    return [DefaultInfo(files = depset(outs))]

_tip_cargo_binary = rule(
    implementation = _tip_cargo_binary_impl,
    attrs = {
        "srcs": attr.label(mandatory = True, doc = "Upstream Rust workspace source tree."),
        "cargo_toml": attr.label(mandatory = True, allow_single_file = True, doc = "Root Cargo.toml."),
        "package": attr.string(doc = "Optional Cargo workspace --package name."),
        "bins": attr.string_list(mandatory = True, doc = "Binary names to build and export."),
        "cargo_flags": attr.string_list(doc = "Extra flags passed to cargo build."),
        "_rust_bin": attr.label(
            default = "@tip_rust//:bin/rustc" if HAS_TIP_RUST else None,
            allow_single_file = True,
            cfg = "exec",
        ),
        "_rust_tree": attr.label(
            default = "@tip_rust//:tree",
            cfg = "exec",
        ),
    },
)

def tip_cargo_binary(name, **kwargs):
    """Manual-tagged linux/amd64 Cargo release build via declarative Starlark action."""
    _tip_cargo_binary(name = name, tags = ["manual"], **kwargs)
