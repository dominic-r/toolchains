# BUILD.bazel of @upstream_llvm, the LLVM/Clang/LLD/runtimes source tree (bazel/upstream.bzl).
package(default_visibility = ["//visibility:public"])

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
            "compiler-rt/**",
            "libcxx/**",
            "libcxxabi/**",
            "libunwind/**",
            "runtimes/**",
            "third-party/**",
        ],
        exclude = [
            "BUILD.bazel",
            "REPO.bazel",
            "commit.bzl",
            "**/test/**",
            "**/tests/**",
            "**/unittests/**",
            "**/docs/**",
            "**/examples/**",
            "**/benchmarks/**",
            "**/www/**",
        ],
        allow_empty = True,
    ),
)
