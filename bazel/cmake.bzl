"""Declarative Starlark rule for CMake + Ninja native toolchain builds."""

load(
    "//bazel:native.bzl",
    "NATIVE_TOOLCHAINS",
    "manual_tags",
    "native_common_attrs",
    "run_native_spec",
)

def _cmake_toolchain_build_impl(ctx):
    spec = {
        "mode": "cmake",
        "source_subdir": ctx.attr.source_subdir,
        "pass_asm_compiler": ctx.attr.pass_asm_compiler,
        "cmake_defines": ctx.attr.cmake_defines,
        "build_targets": ctx.attr.build_targets,
        "precompile_c_obj_candidates": ctx.attr.precompile_c_obj_candidates,
        "precompile_c_include_dir": ctx.attr.precompile_c_include_dir,
        "host_tool_defines": ctx.attr.host_tool_defines,
        "version_from_cmake_prefix": ctx.attr.version_from_cmake_prefix,
        "stage_build_bins": ctx.attr.stage_build_bins,
        "optional_build_bins": ctx.attr.optional_build_bins,
        "stage_install_bins": ctx.attr.stage_install_bins,
        "stage_install_dirs": ctx.attr.stage_install_dirs,
        "stage_src_files": ctx.attr.stage_src_files,
        "extra_destdir_targets": ctx.attr.extra_destdir_targets,
        "extra_build_bins": ctx.attr.extra_build_bins,
    }
    return run_native_spec(ctx, spec)

_cmake_toolchain_build = rule(
    implementation = _cmake_toolchain_build_impl,
    attrs = native_common_attrs(
        default_mnemonic = "CMakeToolchainBuild",
        include_dep = True,
        include_host_tool = True,
        include_extra_out = True,
    ) | {
        "source_subdir": attr.string(doc = "Optional CMake source subdirectory relative to root_file."),
        "pass_asm_compiler": attr.bool(default = False, doc = "Pass -DCMAKE_ASM_COMPILER=$CC."),
        "cmake_defines": attr.string_dict(doc = "KEY=VALUE entries passed to cmake as -DKEY=VALUE."),
        "build_targets": attr.string_list(mandatory = True, doc = "Ninja targets to build."),
        "precompile_c_obj_candidates": attr.string_list(doc = "Candidate C files to precompile to {PRECOMPILE_OBJ}."),
        "precompile_c_include_dir": attr.string(doc = "Include dir for precompile_c_obj_candidates."),
        "host_tool_defines": attr.string_dict(doc = "CMake define name -> relative path under host_tool."),
        "version_from_cmake_prefix": attr.string(doc = "Extract <PREFIX>_{MAJOR,MINOR,PATCH} from CMakeLists.txt (fails closed if missing)."),
        "stage_build_bins": attr.string_dict(doc = "Build-dir relpath -> staged executable relpath."),
        "optional_build_bins": attr.string_dict(doc = "Optional build-dir relpath -> staged executable relpath."),
        "stage_install_bins": attr.string_dict(doc = "Install-prefix relpath -> staged executable relpath."),
        "stage_install_dirs": attr.string_dict(doc = "Install-prefix relpath -> staged directory relpath."),
        "stage_src_files": attr.string_dict(doc = "Source-tree relpath -> staged 0644 file relpath."),
        "extra_destdir_targets": attr.string_list(doc = "Ninja targets installed via DESTDIR into extra_out_dir."),
        "extra_build_bins": attr.string_dict(doc = "Build-dir relpath -> extra_out_dir executable relpath."),
    },
    toolchains = NATIVE_TOOLCHAINS,
    fragments = ["cpp"],
)

def cmake_toolchain_build(name, **kwargs):
    """Manual-tagged, declarative CMake + Ninja build for native toolchains."""
    _cmake_toolchain_build(name = name, **manual_tags(kwargs))
