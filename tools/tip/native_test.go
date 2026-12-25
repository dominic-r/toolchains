package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractCMakeVersionFailClosed(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"CMakeLists.txt": "project(zig)\nset(ZIG_VERSION_MAJOR 0)\nset(ZIG_VERSION_MINOR 16)\nset(ZIG_VERSION_PATCH 1)\n",
	})
	got, err := extractCMakeVersion(dir, "ZIG_VERSION", "r20261225.1", "abcdef1234567890")
	if err != nil {
		t.Fatalf("extractCMakeVersion valid: %v", err)
	}
	if want := "0.16.1-d5.r20261225.1+abcdef123"; got != want {
		t.Errorf("extractCMakeVersion = %q, want %q", got, want)
	}

	for _, tc := range []struct {
		name, cmake, prefix, release, rev, wantErr string
	}{
		{"missing major", "set(ZIG_VERSION_MINOR 16)\nset(ZIG_VERSION_PATCH 0)\n", "ZIG_VERSION", "r1", "abc", "ZIG_VERSION_MAJOR"},
		{"missing minor", "set(ZIG_VERSION_MAJOR 0)\nset(ZIG_VERSION_PATCH 0)\n", "ZIG_VERSION", "r1", "abc", "ZIG_VERSION_MINOR"},
		{"missing patch", "set(ZIG_VERSION_MAJOR 0)\nset(ZIG_VERSION_MINOR 16)\n", "ZIG_VERSION", "r1", "abc", "ZIG_VERSION_PATCH"},
		{"empty release", "set(ZIG_VERSION_MAJOR 0)\nset(ZIG_VERSION_MINOR 16)\nset(ZIG_VERSION_PATCH 0)\n", "ZIG_VERSION", "", "abc", "empty release"},
		{"empty rev", "set(ZIG_VERSION_MAJOR 0)\nset(ZIG_VERSION_MINOR 16)\nset(ZIG_VERSION_PATCH 0)\n", "ZIG_VERSION", "r1", "", "empty revision"},
		{"bad prefix", "", "ZIG-BAD", "r1", "abc", "invalid version_from_cmake_prefix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			writeFiles(t, d, map[string]string{"CMakeLists.txt": tc.cmake})
			_, err := extractCMakeVersion(d, tc.prefix, tc.release, tc.rev)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestExpandTokensAndPathValidation(t *testing.T) {
	got, err := expandTokens("-s {PRECOMPILE_OBJ} -d5-{TIP_RELEASE}", map[string]string{
		"{PRECOMPILE_OBJ}": "/tmp/cpu.o",
		"{TIP_RELEASE}":    "r20261225.1",
	})
	if err != nil || got != "-s /tmp/cpu.o -d5-r20261225.1" {
		t.Fatalf("expandTokens = %q, %v", got, err)
	}
	if _, err := expandTokens("-s {PRECOMPILE_OBJ}", map[string]string{"{PRECOMPILE_OBJ}": ""}); err == nil {
		t.Error("expandTokens should fail on empty token value")
	}
	for _, bad := range []string{"", ".", "..", "/etc/passwd", "../escape", "a/../b"} {
		if err := validateRelPath("test", bad); err == nil {
			t.Errorf("validateRelPath(%q) succeeded, want error", bad)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`} {
		if err := validateSingleName("test", bad); err == nil {
			t.Errorf("validateSingleName(%q) succeeded, want error", bad)
		}
	}
}

func TestRewriteShebangsAndStripPrune(t *testing.T) {
	stage := t.TempDir()
	writeFiles(t, stage, map[string]string{
		"bin/pip3":                         "#!" + filepath.Join(stage, "bin/python3.14") + "\nprint('pip')\n",
		"bin/other":                        "#!/bin/sh\necho ok\n",
		"lib/python3.14/test/a.py":         "x",
		"lib/python3.14/__pycache__/a.pyc": "x",
		"lib/python3.14/keep.py":           "ok",
	})
	if err := os.Chmod(filepath.Join(stage, "bin/pip3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := createBinSymlinks(stage, map[string]string{"python": "python3"}); err != nil {
		t.Fatal(err)
	}
	if link, err := os.Readlink(filepath.Join(stage, "bin/python")); err != nil || link != "python3" {
		t.Fatalf("bin/python symlink = %q, %v", link, err)
	}
	if err := rewriteShebangs(stage, "bin/python", "#!/usr/bin/env python3"); err != nil {
		t.Fatal(err)
	}
	pipData, _ := os.ReadFile(filepath.Join(stage, "bin/pip3"))
	if string(pipData) != "#!/usr/bin/env python3\nprint('pip')\n" {
		t.Errorf("rewritten pip3 = %q", pipData)
	}
	otherData, _ := os.ReadFile(filepath.Join(stage, "bin/other"))
	if string(otherData) != "#!/bin/sh\necho ok\n" {
		t.Errorf("untouched other = %q", otherData)
	}
	if err := stripStageDirs(stage, []string{"lib/python*/test"}); err != nil {
		t.Fatal(err)
	}
	if err := pruneDirNames(stage, []string{"__pycache__"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stage, "lib/python3.14/test")); !os.IsNotExist(err) {
		t.Error("test dir should have been stripped")
	}
	if _, err := os.Stat(filepath.Join(stage, "lib/python3.14/__pycache__")); !os.IsNotExist(err) {
		t.Error("__pycache__ should have been pruned")
	}
	if _, err := os.Stat(filepath.Join(stage, "lib/python3.14/keep.py")); err != nil {
		t.Errorf("keep.py unexpectedly removed: %v", err)
	}
}

func TestWrapNodeJSSymlinks(t *testing.T) {
	stage := t.TempDir()
	writeFiles(t, stage, map[string]string{
		"bin/node":                                   "binary",
		"lib/node_modules/npm/bin/npm-cli.js":        "console.log('npm')",
		"lib/node_modules/corepack/dist/corepack.js": "console.log('cp')",
	})
	if err := os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", filepath.Join(stage, "bin/npm")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("node", filepath.Join(stage, "bin/nodejs")); err != nil {
		t.Fatal(err)
	}
	if err := wrapNodeJSSymlinks(stage); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(filepath.Join(stage, "bin/npm"))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o755 {
		t.Fatalf("bin/npm mode = %v, %v; want regular 0755", fi, err)
	}
	body, _ := os.ReadFile(filepath.Join(stage, "bin/npm"))
	if !strings.Contains(string(body), `exec "$BIN_DIR/node" "$BIN_DIR/../lib/node_modules/npm/bin/npm-cli.js" "$@"`) {
		t.Errorf("unexpected wrapper body:\n%s", body)
	}
	if nfi, err := os.Lstat(filepath.Join(stage, "bin/nodejs")); err != nil || nfi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("non-JS symlink should remain untouched: %v, %v", nfi, err)
	}

	badStage := t.TempDir()
	writeFiles(t, badStage, map[string]string{"bin/keep": "ok"})
	if err := os.Symlink("../../outside.js", filepath.Join(badStage, "bin/bad")); err != nil {
		t.Fatal(err)
	}
	if err := wrapNodeJSSymlinks(badStage); err == nil || !strings.Contains(err.Error(), "escaping") {
		t.Errorf("escaping symlink err = %v, want escaping error", err)
	}
}

func TestRenderBootstrapTomlAndSpecValidation(t *testing.T) {
	spec := &nativeSpec{
		Mode:              "bootstrap_toml",
		BootstrapProfile:  "compiler",
		LLVMTargets:       []string{"X86", "AArch64", "WebAssembly"},
		RustBuildTargets:  []string{"x86_64-unknown-linux-gnu"},
		RustTools:         []string{"cargo", "clippy", "rustfmt"},
		RustChannel:       "nightly",
		DescriptionPrefix: "d5-internal",
		DebuginfoLevel:    0,
		RustLLD:           true,
		CargoNativeStatic: true,
	}
	got, err := renderBootstrapToml(spec, "r20261225.1", "/tmp/stage")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`profile = "compiler"`,
		`targets = "X86;AArch64;WebAssembly"`,
		`tools = ["cargo", "clippy", "rustfmt"]`,
		`description = "d5-internal (r20261225.1)"`,
		`prefix = "/tmp/stage"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("bootstrap.toml missing %q:\n%s", want, got)
		}
	}

	badPath := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"mode":"make","unknown_field":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readNativeSpec(badPath); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("readNativeSpec unknown field err = %v", err)
	}
}
