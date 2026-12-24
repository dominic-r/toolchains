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

func TestRewritePythonShebangs(t *testing.T) {
	stage := t.TempDir()
	binDir := filepath.Join(stage, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pip := filepath.Join(binDir, "pip3")
	sh := filepath.Join(binDir, "python3-config")
	elf := filepath.Join(binDir, "python3.15")
	if err := os.WriteFile(pip, []byte("#!"+filepath.Join(stage, "bin", "python3.15")+"\nimport sys\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sh, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(elf, []byte("\x7fELFbinary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("python3.15", filepath.Join(binDir, "python3")); err != nil {
		t.Fatal(err)
	}

	if err := rewritePythonShebangs(binDir, stage); err != nil {
		t.Fatal(err)
	}
	gotPip, err := os.ReadFile(pip)
	if err != nil {
		t.Fatal(err)
	}
	if want := "#!/usr/bin/env python3\nimport sys\n"; string(gotPip) != want {
		t.Fatalf("pip3 = %q, want %q", gotPip, want)
	}
	gotSh, _ := os.ReadFile(sh)
	if string(gotSh) != "#!/bin/sh\necho ok\n" {
		t.Fatalf("python3-config modified: %q", gotSh)
	}
	gotElf, _ := os.ReadFile(elf)
	if string(gotElf) != "\x7fELFbinary" {
		t.Fatalf("python3.15 modified: %q", gotElf)
	}
}

func TestPrunePythonStage(t *testing.T) {
	stage := t.TempDir()
	keep := filepath.Join(stage, "lib", "python3.15", "json", "__init__.py")
	cache := filepath.Join(stage, "lib", "python3.15", "json", "__pycache__", "__init__.pyc")
	testFile := filepath.Join(stage, "lib", "python3.15", "test", "test_os.py")
	for _, p := range []string{keep, cache, testFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := prunePythonStage(stage); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("expected %s to remain: %v", keep, err)
	}
	for _, gone := range []string{filepath.Dir(cache), filepath.Dir(testFile)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be pruned, stat err = %v", gone, err)
		}
	}
}
