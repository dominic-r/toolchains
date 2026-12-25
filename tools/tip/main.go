// Command tip holds build-time binary checks, CL stamping, archive smoke tests,
// and release signing for d5toolchains (mirrored to github.com/dominic-r/toolchains).
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "check":
		os.Exit(runCheck(os.Args[2:]))
	case "smoke":
		os.Exit(runSmoke(os.Args[2:]))
	case "sign":
		os.Exit(runSign(os.Args[2:]))
	case "stamp":
		os.Exit(runStamp(os.Args[2:]))
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  tip check [--comment C] [--glibc V] [--minos V] [--stamp FILE] DIR...
  tip smoke ARCHIVE SPEC_FILE
  tip sign --tag TAG --out FILE --product P --commit SHA --run-id ID/ATTEMPT --token-file FILE [--server URL] [--platform GLOB=OS-ARCH]... FILE...
  tip stamp --target T --upstream U [--cl N] [--rev SHA] [--seq N] [--date YYYYMMDD]`)
	os.Exit(2)
}
