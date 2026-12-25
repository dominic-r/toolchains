# toolchains

> [!WARNING]
> **Experimental / Work in Progress.** This repository is experimental and under active development for internal d5 use. Targets, Bazel rules, archive layouts, and bootstrap tooling may change or break without notice.

Hermetic `linux/amd64` and `wasi/wasm32` from-source Bazel toolchain builds, written in pure Bazel/Starlark and Go with zero shell scripts.

Licensed under the [Apache License 2.0](LICENSE).

## What this builds

- **Compilers & runtimes:** `go`, `rust`, `llvm` (`clang`/`lld`/runtimes), `zig`, `node`, `python`, `jdk` (OpenJDK 25u)
- **Proto, math & WASM libraries:** `buf`, `git`, `protoc`, `mpfr` (`gmp` + `mpfr`), `lean`, `quickjs` (`wasi/wasm32`), `tesseract` (`wasi/wasm32`), `pgbouncer`
- **Build, web & ops tooling:** `bazelisk`, `pnpm`, `rcodesign`, `esbuild`, `oxlint`, `swc`, `typst`, `caddy`, `restic`, `tailscale`, `pebble`, `victoriametrics`, `victorialogs`, `zoekt`, `copybara`

## Building

All heavy targets under `targets/<name>/` are tagged `manual` so wildcard queries and tests stay fast.

```sh
# Run tooling unit tests
bazel test //tools/tip/...

# Build a specific target archive (linux/amd64)
bazel build //targets/go:linux_amd64

# Run a target's smoke test
bazel test //targets/go:smoke
```

## Layout

- `bazel/`: Starlark build, archive, stamping, and upstream-fetch rules.
- `platforms/`: `linux/amd64` and `wasi/wasm32` Bazel platform definitions.
- `targets/`: Declarative `BUILD.bazel` targets and `sources.json` upstream commit pins.
- `tools/tip/`: Tested Go CLI driving native/Cargo/Go builds, ELF/glibc checks, smoke tests, and manifest stamping.
