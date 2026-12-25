package main

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("TIP_SMOKE_TOOL") != "" {
		switch os.Args[1] {
		case "echo":
			fmt.Println(os.Args[2])
		case "stderr":
			fmt.Fprintln(os.Stderr, os.Args[2])
		case "cat":
			data, err := os.ReadFile(os.Args[2])
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			_, _ = os.Stdout.Write(data)
		case "env":
			fmt.Println(os.Getenv(os.Args[2]))
		case "fail":
			fmt.Fprintln(os.Stderr, "rejected")
			os.Exit(3)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type tarEntry struct {
	name, body, link string
	mode             int64
}

func writeTarGz(t *testing.T, entries []tarEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		switch {
		case e.link != "":
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		case strings.HasSuffix(e.name, "/"):
			h.Typeflag = tar.TypeDir
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []interface{ Close() error }{tw, gz, f} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func writeSpec(t *testing.T, spec string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checks.json")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSmoke(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	selfBytes, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	prevExtra := smokeTestExtraEnv
	smokeTestExtraEnv = []string{"TIP_SMOKE_TOOL=1"}
	t.Cleanup(func() { smokeTestExtraEnv = prevExtra })

	archive := writeTarGz(t, []tarEntry{
		{name: "x-1.0.linux-amd64/", mode: 0o755},
		{name: "x-1.0.linux-amd64/VERSION", body: "1.0\n", mode: 0o644},
		{name: "x-1.0.linux-amd64/lib/libx.a", body: "!<arch>\n", mode: 0o644},
		{name: "x-1.0.linux-amd64/bin/tool", body: string(selfBytes), mode: 0o755},
		{name: "x-1.0.linux-amd64/bin/escape", link: self},
		{name: "x-1.0.linux-amd64/x.wasm", body: string(wasmModule([][2]string{{"wasi_snapshot_preview1", "fd_write"}},
			[]string{"malloc"})), mode: 0o644},
	})

	for _, tc := range []struct {
		name, spec string
		want       []string
	}{
		{"passing checks", `[
			{"file": "lib/libx.a"},
			{"run": ["bin/tool", "echo", " 1.0 "], "stdout": "1.0"},
			{"run": ["bin/tool", "cat", "VERSION"], "stdout_file": "VERSION"},
			{"run": ["bin/tool", "stderr", "tool v1.0 (built)"], "contains": "tool v1.0"},
			{"run": ["bin/tool", "echo", "tool v1.0 (built)"], "contains": "tool v1.0"},
			{"run": ["bin/tool", "env", "CONF"], "env": {"CONF": "{TREE}/VERSION"}, "contains": "/VERSION"},
			{"run": ["bin/tool", "fail"], "expect_failure": true, "contains": "rejected"},
			{"wasm": "x.wasm", "exports": ["malloc"], "imports": ["wasi_snapshot_preview1", "env"]}
		]`, nil},
		{"wasm interface", `[{"wasm": "x.wasm", "exports": ["malloc", "free"], "imports": ["wasi_snapshot_preview1"]}]`,
			[]string{"no export free; imports from env"}},
		{"missing file", `[{"file": "lib/liby.a"}]`, []string{"liby.a: no such file or directory"}},
		{"escaping symlink binary", `[{"run": ["bin/escape", "echo", "hi"], "stdout": "hi"}]`, []string{"escapes"}},
		{"other stdout", `[{"run": ["bin/tool", "echo", "2.0"], "stdout_file": "VERSION"}]`,
			[]string{`stdout "2.0", want "1.0" from VERSION`}},
		{"stdout misses stderr", `[{"run": ["bin/tool", "stderr", "1.0"], "stdout": "1.0"}]`,
			[]string{`stdout "", want "1.0"`}},
		{"failing run", `[{"run": ["bin/tool", "fail"], "stdout": ""}]`, []string{"exit status 3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := smoke(archive, writeSpec(t, tc.spec))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("smoke = %q, want %d problems containing %q", got, len(tc.want), tc.want)
			}
			for i := range got {
				if !strings.Contains(got[i], tc.want[i]) {
					t.Errorf("problem %d = %q, want it to contain %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestSmokeSpecErrors(t *testing.T) {
	archive := writeTarGz(t, []tarEntry{{name: "x/VERSION", body: "1\n", mode: 0o644}})
	for _, tc := range []struct{ spec, want string }{
		{`[]`, "no checks"},
		{`[{"file": "VERSION", "stdout": "1"}]`, `"file" takes no`},
		{`[{"run": ["VERSION"]}]`, `exactly one of`},
		{`[{"run": ["VERSION"], "stdout": "1", "contains": "1"}]`, `exactly one of`},
		{`[{"files": "VERSION"}]`, `unknown field "files"`},
		{`[{"wasm": "x.wasm"}]`, `"wasm" takes "exports", "imports" or both`},
		{`[{"wasm": "x.wasm", "exports": ["f"], "stdout": ""}]`, `"wasm" takes only`},
		{`[{"exports": ["f"]}]`, `need "wasm"`},
	} {
		_, err := smoke(archive, writeSpec(t, tc.spec))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("smoke with spec %s: error %v, want one containing %q", tc.spec, err, tc.want)
		}
	}
}

func TestUnpackStaysInside(t *testing.T) {
	outside := t.TempDir()
	for _, tc := range []struct {
		name    string
		entries []tarEntry
	}{
		{"dot-dot", []tarEntry{{name: "x/../../escaped", body: "x", mode: 0o644}}},
		{"symlinked directory", []tarEntry{
			{name: "x/out", link: outside},
			{name: "x/out/escaped", body: "x", mode: 0o644},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := unpack(writeTarGz(t, tc.entries), dir); err == nil {
				t.Error("unpack succeeded")
			}
			for _, d := range []string{outside, filepath.Dir(dir)} {
				entries, _ := os.ReadDir(d)
				names := make([]string, len(entries))
				for i, e := range entries {
					names[i] = e.Name()
				}
				if slices.Contains(names, "escaped") {
					t.Errorf("unpack wrote %s/escaped", d)
				}
			}
		})
	}
}
