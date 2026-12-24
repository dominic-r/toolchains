package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseZigVersionStampsD5Internal(t *testing.T) {
	cmake := "set(ZIG_VERSION_MAJOR 0)\nset(ZIG_VERSION_MINOR 18)\nset(ZIG_VERSION_PATCH 0)\n"
	got := parseZigVersion(cmake, "18ce961fca33704095d3d09ddbc34703164812d0")
	want := "0.18.0-d5+18ce961fc"
	if got != want {
		t.Fatalf("parseZigVersion = %q; want %q", got, want)
	}
}

func TestSplitCSVTrimsAndDropsEmpty(t *testing.T) {
	got := splitCSV(" oxlint , , oxfmt ")
	if len(got) != 2 || got[0] != "oxlint" || got[1] != "oxfmt" {
		t.Fatalf("splitCSV = %v; want [oxlint oxfmt]", got)
	}
}

func TestResolveCCompilerPrefersSiblingCC(t *testing.T) {
	dir := t.TempDir()
	cxx := filepath.Join(dir, "c++")
	cc := filepath.Join(dir, "cc")
	if err := os.WriteFile(cxx, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveCCompiler(cxx); got != cxx {
		t.Fatalf("without sibling cc: got %q, want %q", got, cxx)
	}
	if err := os.WriteFile(cc, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveCCompiler(cxx); got != cc {
		t.Fatalf("with sibling cc: got %q, want %q", got, cc)
	}
}
