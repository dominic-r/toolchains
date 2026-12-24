package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestRewriteNodeBinSymlinks(t *testing.T) {
	stage := t.TempDir()
	binDir := filepath.Join(stage, "bin")
	npmCLI := filepath.Join(stage, "lib", "node_modules", "npm", "bin", "npm-cli.js")
	npxCLI := filepath.Join(stage, "lib", "node_modules", "npm", "bin", "npx-cli.js")
	corepackCLI := filepath.Join(stage, "lib", "node_modules", "corepack", "dist", "corepack.js")
	for _, p := range []string{npmCLI, npxCLI, corepackCLI} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("console.log('ok');\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeNode := filepath.Join(binDir, "node")
	if err := os.WriteFile(fakeNode, []byte("#!/bin/sh\nprintf '%s' \"$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", filepath.Join(binDir, "npm")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../lib/node_modules/npm/bin/npx-cli.js", filepath.Join(binDir, "npx")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../lib/node_modules/corepack/dist/corepack.js", filepath.Join(binDir, "corepack")); err != nil {
		t.Fatal(err)
	}

	if err := rewriteNodeBinSymlinks(stage); err != nil {
		t.Fatalf("rewriteNodeBinSymlinks: %v", err)
	}
	for _, tc := range []struct {
		name string
		rel  string
	}{
		{"npm", "lib/node_modules/npm/bin/npm-cli.js"},
		{"npx", "lib/node_modules/npm/bin/npx-cli.js"},
		{"corepack", "lib/node_modules/corepack/dist/corepack.js"},
	} {
		p := filepath.Join(binDir, tc.name)
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("lstat %s: %v", tc.name, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("%s must be a regular wrapper file, not a symlink", tc.name)
		}
		if fi.Mode().Perm()&0o111 == 0 {
			t.Fatalf("%s wrapper mode %v is not executable", tc.name, fi.Mode().Perm())
		}
		out, err := exec.Command(p, "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("direct exec %s: %v (%s)", tc.name, err, out)
		}
		if !strings.HasSuffix(string(out), "/../"+tc.rel+" --version") {
			t.Fatalf("direct exec %s got %q, want suffix %q", tc.name, out, "/../"+tc.rel+" --version")
		}
	}

	// Verify invoking through an external symlink resolves back to the real bin/ directory.
	extDir := t.TempDir()
	extLink := filepath.Join(extDir, "npm")
	if err := os.Symlink(filepath.Join(binDir, "npm"), extLink); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(extLink, "pack", "--silent").CombinedOutput()
	if err != nil {
		t.Fatalf("symlink exec npm: %v (%s)", err, out)
	}
	if !strings.HasSuffix(string(out), "/../lib/node_modules/npm/bin/npm-cli.js pack --silent") {
		t.Fatalf("symlink exec npm got %q", out)
	}

	// Verify escaping symlinks are rejected fail-closed.
	badStage := t.TempDir()
	badBin := filepath.Join(badStage, "bin")
	if err := os.MkdirAll(badBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside.js", filepath.Join(badBin, "npm")); err != nil {
		t.Fatal(err)
	}
	if err := rewriteNodeBinSymlinks(badStage); err == nil {
		t.Fatal("rewriteNodeBinSymlinks accepted escaping symlink")
	}
}
