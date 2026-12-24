"""Google-style CL and d5-internal release stamping for d5toolchains archives."""

load("@bazel_skylib//rules:write_file.bzl", "write_file")
load("@tip_env//:env.bzl", "TIP_BUILD_CL", "TIP_BUILD_REV", "TIP_RELEASE", "TIP_VERSION")

def stamped_version(target):
    """Returns the release version string (TIP_VERSION in CI, `<target>-d5-dev` locally)."""
    return TIP_VERSION if TIP_VERSION != "dev" else (target + "-d5-dev")

def d5_stamp_id(target, upstream_ref = ""):
    """Returns an explicit internal d5 toolchain version identifier (e.g. d5.r20261223.1+abcdef12)."""
    short = upstream_ref[:8] if upstream_ref else "local"
    return "d5.%s.%s+%s" % (target, TIP_RELEASE, short)

def toolchain_manifest(name, target, upstream_ref = "", extra = None):
    """Writes TOOLCHAIN_MANIFEST.json carrying target, d5-internal stamp, release, Gerrit CL, and git rev."""
    doc = {
        "schema": "d5.toolchain-manifest.v1",
        "vendor": "d5-internal",
        "target": target,
        "version": stamped_version(target),
        "d5_stamp": d5_stamp_id(target, upstream_ref),
        "release": TIP_RELEASE,
        "cl": TIP_BUILD_CL,
        "rev": TIP_BUILD_REV,
    }
    if upstream_ref:
        doc["upstream"] = upstream_ref
    if extra:
        for k, v in sorted(extra.items()):
            doc[k] = v
    write_file(
        name = name,
        out = "TOOLCHAIN_MANIFEST.json",
        content = [json.encode_indent(doc, indent = "  "), ""],
        tags = ["manual"],
    )
