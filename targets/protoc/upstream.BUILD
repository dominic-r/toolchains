# BUILD.bazel of @upstream_protoc, the protobuf source tree (bazel/upstream.bzl).
package(default_visibility = ["//visibility:public"])

exports_files(["LICENSE"])

filegroup(
    name = "srcs",
    srcs = glob(["**"]),
)

filegroup(
    name = "protos",
    srcs = glob(
        ["src/google/protobuf/**/*.proto"],
        exclude = ["src/google/protobuf/**/*test*.proto"],
    ),
)
