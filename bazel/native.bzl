"""Shared pure-Starlark runner invoking `//tools/tip native-build` with typed JSON specs."""

load("@rules_cc//cc:action_names.bzl", "ACTION_NAMES")
load("@rules_cc//cc:find_cc_toolchain.bzl", "find_cc_toolchain", "use_cc_toolchain")
load("@rules_cc//cc/common:cc_common.bzl", "cc_common")
load("@rules_foreign_cc//toolchains/native_tools:native_tools_toolchain.bzl", "tool_targets")
load("@tip_env//:env.bzl", "TIP_BUILD_REV", "TIP_NATIVE_CACHE", "TIP_RELEASE")
load("@tip_deps//:deps.bzl", "HAS_TIP_RUST")

NATIVE_TOOLCHAINS = use_cc_toolchain() + [
    "@rules_foreign_cc//toolchains:cmake_toolchain",
    "@rules_foreign_cc//toolchains:ninja_toolchain",
]

def manual_tags(kwargs):
    """Returns a copy of kwargs with the 'manual' tag ensured."""
    out = dict(kwargs)
    tags = list(out.pop("tags", []))
    if "manual" not in tags:
        tags.append("manual")
    out["tags"] = tags
    return out

def native_common_attrs(
        default_mnemonic = "NativeToolchainBuild",
        include_rust = False,
        include_jdk = False,
        include_dep = False,
        include_host_tool = False,
        include_extra_out = False,
        include_meson = False,
        include_network = False,
        include_post_install = False):
    """Returns standard typed attributes shared by declarative native toolchain build rules."""
    attrs = {
        "srcs": attr.label(mandatory = True),
        "root_file": attr.label(mandatory = True, allow_single_file = True),
        "out_dir": attr.string(mandatory = True),
        "mnemonic": attr.string(default = default_mnemonic),
        "extra_tools": attr.label_list(cfg = "exec"),
        "tool_data": attr.label_keyed_string_dict(allow_files = True, cfg = "exec"),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    }
    if include_extra_out:
        attrs["extra_out_dir"] = attr.string()
    if include_host_tool:
        attrs["host_tool"] = attr.label(cfg = "exec")
    if include_dep:
        attrs["dep_dir"] = attr.label()
        attrs["dep_dirs"] = attr.label_list()
    if include_jdk:
        attrs["boot_jdk_root"] = attr.label(allow_single_file = True, cfg = "exec")
        attrs["boot_jdk_files"] = attr.label(cfg = "exec")
    if include_rust:
        attrs["_rust_bin"] = attr.label(
            default = "@tip_rust//:bin/rustc" if HAS_TIP_RUST else None,
            allow_single_file = True,
            cfg = "exec",
        )
        attrs["_rust_tree"] = attr.label(
            default = "@tip_rust//:tree" if HAS_TIP_RUST else None,
            cfg = "exec",
        )
    if include_meson:
        attrs["_meson_py"] = attr.label(default = "@meson_src//:meson.py", allow_single_file = True, cfg = "exec")
        attrs["_meson_srcs"] = attr.label(default = "@meson_src//:srcs", cfg = "exec")
    if include_network:
        attrs["requires_network"] = attr.bool(default = False)
    if include_post_install:
        attrs["post_install_src"] = attr.label()
        attrs["post_install_root_file"] = attr.label(allow_single_file = True)
    return attrs

def resolve_foreign_tool_bin(tc_data, bin_name):
    if bin_name == "ninja" and tc_data.env:
        real = tc_data.env.get("REAL_NINJA", "")
        if real and (real.startswith("external/") or real.startswith("bazel-out/") or real.startswith("/")):
            return real
    rel = tc_data.path
    if rel and (rel.startswith("external/") or rel.startswith("bazel-out/") or rel.startswith("/")):
        return rel
    for t in tool_targets(tc_data):
        files = t[DefaultInfo].files.to_list()
        for f in files:
            if f.is_directory and rel:
                return f.path + "/" + rel
            if rel and f.path.endswith("/" + rel):
                return f.path
        for f in files:
            if not f.is_directory and f.basename == bin_name:
                return f.path
    return rel

def single_dir_path(target):
    if target == None:
        return ""
    files = target[DefaultInfo].files.to_list()
    return files[0].path if len(files) == 1 else ""

def _common_dir(files):
    if not files:
        return ""
    common = files[0].dirname.split("/")
    for f in files[1:]:
        parts = f.dirname.split("/")
        n = min(len(common), len(parts))
        i = 0
        for j in range(n):
            if common[j] != parts[j]:
                break
            i = j + 1
        common = common[:i]
    return "/".join(common)

def run_native_spec(ctx, spec, use_rust = False, upstream_sha = ""):
    """Writes a typed JSON native build spec and invokes `//tools/tip native-build`."""
    spec_file = ctx.actions.declare_file(ctx.label.name + ".native_spec.json")
    ctx.actions.write(
        output = spec_file,
        content = json.encode_indent(spec, indent = "  ") + "\n",
    )

    out = ctx.actions.declare_directory(ctx.label.name + "/" + ctx.attr.out_dir)
    outputs = [out]
    extra_out = None
    extra_out_dir = getattr(ctx.attr, "extra_out_dir", "")
    if extra_out_dir:
        extra_out = ctx.actions.declare_directory(ctx.label.name + "/" + extra_out_dir)
        outputs.append(extra_out)

    cc_toolchain = find_cc_toolchain(ctx)
    feature_cfg = cc_common.configure_features(
        ctx = ctx,
        cc_toolchain = cc_toolchain,
        requested_features = ctx.features,
        unsupported_features = ctx.disabled_features,
    )
    cc_bin = cc_common.get_tool_for_action(feature_configuration = feature_cfg, action_name = ACTION_NAMES.c_compile)
    cxx_bin = cc_common.get_tool_for_action(feature_configuration = feature_cfg, action_name = ACTION_NAMES.cpp_compile)
    ar_bin = cc_common.get_tool_for_action(feature_configuration = feature_cfg, action_name = ACTION_NAMES.cpp_link_static_library)

    cmake_tc = ctx.toolchains["@rules_foreign_cc//toolchains:cmake_toolchain"]
    ninja_tc = ctx.toolchains["@rules_foreign_cc//toolchains:ninja_toolchain"]

    input_sets = [
        depset([spec_file, ctx.file.root_file]),
        ctx.attr.srcs[DefaultInfo].files,
    ]
    dep_targets = []
    dep_dir = getattr(ctx.attr, "dep_dir", None)
    if dep_dir != None:
        dep_targets.append(dep_dir)
    for d in getattr(ctx.attr, "dep_dirs", []):
        dep_targets.append(d)
    for d in dep_targets:
        input_sets.append(d[DefaultInfo].files)
    post_src = getattr(ctx.attr, "post_install_src", None)
    post_root = getattr(ctx.file, "post_install_root_file", None)
    if post_src != None:
        input_sets.append(post_src[DefaultInfo].files)
    if post_root != None:
        input_sets.append(depset([post_root]))

    tool_sets = [cc_toolchain.all_files]
    for t in tool_targets(cmake_tc.data) + tool_targets(ninja_tc.data):
        tool_sets.append(t[DefaultInfo].files)
    host_tool = getattr(ctx.attr, "host_tool", None)
    if host_tool != None:
        tool_sets.append(host_tool[DefaultInfo].files)
    boot_jdk_root = getattr(ctx.file, "boot_jdk_root", None)
    boot_jdk_files = getattr(ctx.attr, "boot_jdk_files", None)
    if boot_jdk_root != None:
        tool_sets.append(depset([boot_jdk_root]))
    if boot_jdk_files != None:
        tool_sets.append(boot_jdk_files[DefaultInfo].files)
    meson_py = getattr(ctx.file, "_meson_py", None)
    meson_srcs = getattr(ctx.attr, "_meson_srcs", None)
    if meson_py != None:
        tool_sets.append(depset([meson_py]))
    if meson_srcs != None:
        tool_sets.append(meson_srcs[DefaultInfo].files)
    rust_bin = getattr(ctx.file, "_rust_bin", None)
    rust_root = ""
    if use_rust and rust_bin != None:
        tool_sets.append(depset([rust_bin]))
        tool_sets.append(ctx.attr._rust_tree[DefaultInfo].files)
        rust_root = rust_bin.dirname.removesuffix("/bin")

    args = [
        "native-build",
        "--spec=" + spec_file.path,
        "--src=" + ctx.file.root_file.dirname,
        "--out=" + out.path,
        "--cc=" + cc_bin,
        "--cxx=" + cxx_bin,
        "--ar=" + ar_bin,
        "--cmake=" + resolve_foreign_tool_bin(cmake_tc.data, "cmake"),
        "--ninja=" + resolve_foreign_tool_bin(ninja_tc.data, "ninja"),
        "--release=" + TIP_RELEASE,
        "--rev=" + TIP_BUILD_REV,
    ]
    if extra_out != None:
        args.append("--extra-out=" + extra_out.path)
    if post_root != None:
        args.append("--post-install-src=" + post_root.dirname)
    if upstream_sha:
        args.append("--upstream-sha=" + upstream_sha)
    host_tool_path = single_dir_path(host_tool)
    if host_tool_path:
        args.append("--host-tool=" + host_tool_path)
    for d in dep_targets:
        dep_dir_path = single_dir_path(d)
        if not dep_dir_path:
            fail("dep_dir/dep_dirs entry %s must produce a single directory" % d.label)
        args.append("--dep-dir=" + dep_dir_path)
    if boot_jdk_root != None:
        args.append("--boot-jdk=" + boot_jdk_root.dirname)
    if meson_py != None:
        args.append("--meson=" + meson_py.path)
    extra_tools = getattr(ctx.attr, "extra_tools", [])
    tool_providers = [t[DefaultInfo].files_to_run for t in extra_tools]
    if rust_root:
        args.append("--rust-root=" + rust_root)
    for t in extra_tools:
        exe = t[DefaultInfo].files_to_run.executable
        if exe == None:
            fail("extra_tools entry %s must be an executable target" % t.label)
        args.append("--tool-bin=" + exe.path)
    for t, name in getattr(ctx.attr, "tool_data", {}).items():
        files = t[DefaultInfo].files.to_list()
        if not files:
            fail("tool_data entry %s produced no files" % t.label)
        tool_sets.append(t[DefaultInfo].files)
        args.append("--tool-dir=%s=%s" % (name, _common_dir(files)))
    if TIP_NATIVE_CACHE:
        args.append("--cache-dir=" + TIP_NATIVE_CACHE)

    exec_reqs = {}
    if getattr(ctx.attr, "requires_network", False):
        exec_reqs["requires-network"] = "1"
    if TIP_NATIVE_CACHE:
        exec_reqs["no-sandbox"] = "1"

    ctx.actions.run(
        executable = ctx.executable._tip,
        arguments = args,
        inputs = depset(transitive = input_sets),
        tools = [depset(transitive = tool_sets)] + tool_providers,
        outputs = outputs,
        use_default_shell_env = True,
        execution_requirements = exec_reqs,
        mnemonic = ctx.attr.mnemonic,
        progress_message = "Building %s (linux/amd64)" % ctx.label,
    )
    providers = [DefaultInfo(files = depset([out]))]
    if extra_out != None:
        providers.append(OutputGroupInfo(extra = depset([extra_out])))
    return providers

def _stage_dep_files_impl(ctx):
    input_sets = []
    args = ["stage-deps"]
    for d in ctx.attr.dep_dirs:
        p = single_dir_path(d)
        if not p:
            fail("stage_dep_files: dep_dirs entry %s must produce a single directory" % d.label)
        args.append("--dep-dir=" + p)
        input_sets.append(d[DefaultInfo].files)
    outs = []
    for spec_src, dst_rel in sorted(ctx.attr.files.items()):
        out_f = ctx.actions.declare_file(ctx.label.name + "/" + dst_rel)
        args.append("--map=%s=%s" % (spec_src, out_f.path))
        outs.append(out_f)
    ctx.actions.run(
        executable = ctx.executable._tip,
        arguments = args,
        inputs = depset(transitive = input_sets),
        outputs = outs,
        mnemonic = "StageDepFiles",
        progress_message = "Staging dependency files for %{label}",
    )
    return [DefaultInfo(files = depset(outs))]

_stage_dep_files = rule(
    implementation = _stage_dep_files_impl,
    attrs = {
        "dep_dirs": attr.label_list(mandatory = True),
        "files": attr.string_dict(mandatory = True),
        "_tip": attr.label(default = "//tools/tip", executable = True, cfg = "exec"),
    },
)

def stage_dep_files(name, **kwargs):
    """Manual-tagged rule staging explicit files from dep_dirs via //tools/tip stage-deps."""
    _stage_dep_files(name = name, **manual_tags(kwargs))
