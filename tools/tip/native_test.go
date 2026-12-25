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
	if _, err := expandTokens("--with-openssl={DEP:openssl}", map[string]string{"{DEP:zlib}": "/tmp/zlib"}); err == nil {
		t.Error("expandTokens should fail on unresolved {DEP:...} token")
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

func TestDepTokensAndBuildEnv(t *testing.T) {
	root := t.TempDir()
	ssl := filepath.Join(root, "openssl")
	zlib := filepath.Join(root, "zlib")
	for _, dir := range []string{
		filepath.Join(ssl, "bin"),
		filepath.Join(ssl, "include"),
		filepath.Join(ssl, "lib", "pkgconfig"),
		filepath.Join(zlib, "include"),
		filepath.Join(zlib, "lib", "pkgconfig"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	nc := &nativeEnv{
		cc:      "/tc/cc",
		cxx:     "/tc/cxx",
		ar:      "/tc/ar",
		depDirs: []string{ssl, zlib},
		env:     []string{"PATH=/usr/bin", "CPPFLAGS=-DEXISTING=1"},
	}
	tokens, err := nc.depTokens()
	if err != nil {
		t.Fatalf("depTokens: %v", err)
	}
	if tokens["{DEP:openssl}"] != ssl || tokens["{DEP:zlib}"] != zlib {
		t.Fatalf("unexpected depTokens: %v", tokens)
	}
	spec := &nativeSpec{
		UseToolchainCC: true,
		Env:            map[string]string{"CFLAGS": "-O2 -fPIC", "SSL_PREFIX": "{DEP:openssl}"},
	}
	if err := nc.applyBuildEnv(spec, tokens, true); err != nil {
		t.Fatalf("applyBuildEnv: %v", err)
	}
	if got := envLookup(nc.env, "CC"); got != "/tc/cc" {
		t.Errorf("CC = %q, want /tc/cc", got)
	}
	if got := envLookup(nc.env, "CFLAGS"); got != "-O2 -fPIC" {
		t.Errorf("CFLAGS = %q", got)
	}
	if got := envLookup(nc.env, "SSL_PREFIX"); got != ssl {
		t.Errorf("SSL_PREFIX = %q, want %q", got, ssl)
	}
	if got := envLookup(nc.env, "CPPFLAGS"); !strings.HasPrefix(got, "-I"+filepath.Join(ssl, "include")+" -I"+filepath.Join(zlib, "include")) {
		t.Errorf("CPPFLAGS = %q", got)
	}
	if got := envLookup(nc.env, "LDFLAGS"); got != "-L"+filepath.Join(ssl, "lib")+" -L"+filepath.Join(zlib, "lib") {
		t.Errorf("LDFLAGS = %q", got)
	}
	if got := envLookup(nc.env, "PKG_CONFIG_PATH"); got != filepath.Join(ssl, "lib", "pkgconfig")+string(os.PathListSeparator)+filepath.Join(zlib, "lib", "pkgconfig") {
		t.Errorf("PKG_CONFIG_PATH = %q", got)
	}

	dup := &nativeEnv{depDirs: []string{filepath.Join(root, "a", "zlib"), filepath.Join(root, "b", "zlib")}}
	if _, err := dup.depTokens(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate depDirs err = %v, want duplicate error", err)
	}
}

func TestRelocatePkgConfigFiles(t *testing.T) {
	stage := t.TempDir()
	pcPath := filepath.Join(stage, "lib", "pkgconfig", "openssl.pc")
	writeFiles(t, stage, map[string]string{
		"lib/pkgconfig/openssl.pc": "prefix=" + stage + "\nlibdir=" + stage + "/lib\nLibs: -L${libdir} -lssl -lcrypto\n",
	})
	if err := relocatePkgConfigFiles(stage); err != nil {
		t.Fatalf("relocatePkgConfigFiles: %v", err)
	}
	got, err := os.ReadFile(pcPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "prefix=${pcfiledir}/../..\nlibdir=${pcfiledir}/../../lib\nLibs: -L${libdir} -lssl -lcrypto\n"
	if string(got) != want {
		t.Errorf("openssl.pc = %q, want %q", got, want)
	}
}

func TestApplyKconfigOverrides(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".config")
	writeFiles(t, dir, map[string]string{
		".config": "CONFIG_TC=y\n# CONFIG_FOO is not set\nCONFIG_KEEP=y\n",
	})
	if err := applyKconfigOverrides(cfgPath, map[string]string{
		"CONFIG_TC":  "n",
		"CONFIG_FOO": "y",
		"CONFIG_NEW": "y",
	}); err != nil {
		t.Fatalf("applyKconfigOverrides: %v", err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# CONFIG_TC is not set", "CONFIG_FOO=y", "CONFIG_KEEP=y", "CONFIG_NEW=y"} {
		if !strings.Contains(string(got), want) {
			t.Errorf(".config missing %q:\n%s", want, got)
		}
	}
}

func TestExecStageDepsAndBuildCargoEnv(t *testing.T) {
	root := t.TempDir()
	ssl := filepath.Join(root, "openssl")
	pg := filepath.Join(root, "postgres")
	writeFiles(t, root, map[string]string{
		"openssl/lib/ossl-modules/fips.so": "elf",
		"openssl/ssl/openssl-fips.cnf":     "fips",
		"openssl/lib/pkgconfig/libssl.pc":  "Name: libssl\n",
		"postgres/lib/pkgconfig/libpq.pc":  "Name: libpq\n",
	})
	if err := os.Chmod(filepath.Join(ssl, "lib/ossl-modules/fips.so"), 0o755); err != nil {
		t.Fatal(err)
	}
	outFips := filepath.Join(root, "out", "fips.so")
	outCnf := filepath.Join(root, "out", "openssl-fips.cnf")
	if err := execStageDeps([]string{ssl}, []string{
		"openssl:lib/ossl-modules/fips.so=" + outFips,
		"openssl:ssl/openssl-fips.cnf=" + outCnf,
	}); err != nil {
		t.Fatalf("execStageDeps: %v", err)
	}
	if fi, err := os.Stat(outFips); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("outFips mode = %v, %v", fi, err)
	}
	if data, err := os.ReadFile(outCnf); err != nil || string(data) != "fips" {
		t.Errorf("outCnf = %q, %v", data, err)
	}
	env, err := buildCargoEnv(cargoBuildOpts{
		depDirs:  []string{pg, ssl},
		envPairs: []string{"OPENSSL_DIR={DEP:openssl}", "VW_VERSION={TIP_VERSION}"},
		version:  "vaultwarden-v1.38.0-d5.20261225.1",
		release:  "r20261225.1",
	}, root)
	if err != nil {
		t.Fatalf("buildCargoEnv: %v", err)
	}
	if got := envLookup(env, "OPENSSL_DIR"); got != ssl {
		t.Errorf("OPENSSL_DIR = %q, want %q", got, ssl)
	}
	if got := envLookup(env, "VW_VERSION"); got != "vaultwarden-v1.38.0-d5.20261225.1" {
		t.Errorf("VW_VERSION = %q", got)
	}
	if got := envLookup(env, "PKG_CONFIG_PATH"); !strings.Contains(got, filepath.Join(pg, "lib", "pkgconfig")) || !strings.Contains(got, filepath.Join(ssl, "lib", "pkgconfig")) {
		t.Errorf("PKG_CONFIG_PATH = %q", got)
	}
}
