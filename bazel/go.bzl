"""Go builds with the pinned @tip_go, native Local SSD cache reuse on Spot, and Google-style CL stamping."""

load("@tip_env//:env.bzl", "TIP_BUILD_CL", "TIP_BUILD_REV", "TIP_NATIVE_CACHE")

_GOOS = {"linux": "@platforms//os:linux"}
_GOARCH = {"amd64": "@platforms//cpu:x86_64"}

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
    "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
}

def _tip_go_binary_impl(ctx):
    goos, goarch = _go_platform(ctx)
    out = ctx.actions.declare_file(ctx.attr.out)
    ldflags = ["-s", "-w"] + ["-X=%s=%s" % kv for kv in ctx.attr.x_defs.items()]
    args = [
        "go-build",
        "--goroot=" + ctx.file._go_version.dirname,
        "--src=" + ctx.file.go_mod.dirname,
        "--goos=" + goos,
        "--goarch=" + goarch,
        "--ldflags=" + " ".join(ldflags),
        "--out=" + out.path,
    ]
    if TIP_NATIVE_CACHE:
        args.append("--cache-dir=" + TIP_NATIVE_CACHE)
    args.append(ctx.attr.package)
    exec_reqs = {"requires-network": "1"}
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"
    ctx.actions.run(
        executable = ctx.executable._tip,
        inputs = depset([ctx.file.go_mod, ctx.file._go_version], transitive = [
            ctx.attr.srcs[DefaultInfo].files,
            ctx.attr._go_sdk[DefaultInfo].files,
        ]),
        outputs = [out],
        arguments = args,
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
    args = [
        "go-make",
        "--bootstrap=" + ctx.file._go_version.dirname,
        "--src=" + ctx.file.root_file.dirname,
        "--version=" + ctx.attr.version,
        "--goexperiment=" + ctx.attr.goexperiment,
        "--cl=" + TIP_BUILD_CL,
        "--rev=" + TIP_BUILD_REV,
        "--goos=" + goos,
        "--goarch=" + goarch,
        "--out=" + out.path,
    ]
    if TIP_NATIVE_CACHE:
        args.append("--cache-dir=" + TIP_NATIVE_CACHE)
    exec_reqs = {"no-remote-cache": "1"}
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"
    ctx.actions.run(
        executable = ctx.executable._tip,
        inputs = depset([ctx.file.root_file, ctx.file._go_version], transitive = [
            ctx.attr.srcs[DefaultInfo].files,
            ctx.attr._go_sdk[DefaultInfo].files,
        ]),
        outputs = [out],
        arguments = args,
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
