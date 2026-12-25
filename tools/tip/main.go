// Command tip holds build-time binary checks, WASI interface verification, CL stamping,
// release signing, and declarative Go/Cargo/native build & smoke runners for d5toolchains
// (mirrored to github.com/dominic-r/toolchains).
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if filepath.Base(os.Args[0]) == "uname" {
		unameShim()
		return
	}
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "check":
		os.Exit(runCheck(os.Args[2:]))
	case "go-build":
		os.Exit(runGoBuild(os.Args[2:]))
	case "go-make":
		os.Exit(runGoMake(os.Args[2:]))
	case "cargo-build":
		os.Exit(runCargoBuild(os.Args[2:]))
	case "native-build":
		os.Exit(runNativeBuild(os.Args[2:]))
	case "stage-deps":
		os.Exit(runStageDeps(os.Args[2:]))
	case "smoke":
		os.Exit(runSmoke(os.Args[2:]))
	case "sign":
		os.Exit(runSign(os.Args[2:]))
	case "stamp":
		os.Exit(runStamp(os.Args[2:]))
	case "wasm":
		os.Exit(runWasm(os.Args[2:]))
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  tip check [--comment C] [--glibc V] [--minos V] [--stamp FILE] DIR...
  tip go-build --goroot DIR --src DIR --goos OS --goarch ARCH [--ldflags FLAGS] [--cache-dir DIR] --out FILE PACKAGE
  tip go-make --bootstrap DIR --src DIR --version V [--goexperiment E] [--cl CL] [--rev SHA] [--cache-dir DIR] --goos OS --goarch ARCH --out DIR
  tip cargo-build --src DIR [--package PKG] --bins A,B --outs F1,F2 [--rust-root DIR] [--cache-dir DIR] [--release R] [--cl C] [--rev S]
  tip native-build --spec FILE --src DIR --out DIR [--extra-out DIR] --cc FILE --cxx FILE --ar FILE [--cmake FILE] [--ninja FILE] ...
  tip smoke ARCHIVE SPEC_FILE
  tip sign --tag TAG --out FILE --product P --commit SHA --run-id ID/ATTEMPT --token-file FILE [--server URL] [--platform GLOB=OS-ARCH]... FILE...
  tip stamp --target T --upstream U [--cl N] [--rev SHA] [--seq N] [--date YYYYMMDD]
  tip wasm [--exports A,B] [--imports M,N] MODULE.wasm`)
	os.Exit(2)
}
