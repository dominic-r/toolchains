# BUILD.bazel of @upstream_zig, the Zig compiler source tree (bazel/upstream.bzl).
package(default_visibility = ["//visibility:public"])

exports_files(["LICENSE"])

filegroup(
    name = "srcs",
    srcs = glob(
        ["**"],
        exclude = [
            "BUILD.bazel",
            "REPO.bazel",
            "commit.bzl",
            "test/**",
            "doc/**",
        ],
        allow_empty = True,
    ),
)
