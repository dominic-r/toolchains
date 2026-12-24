package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const zigClang = "clang version 20.1.2 (https://github.com/ziglang/zig-bootstrap 7ef74e656cf8ddbd6bf891a8475892aa1afa6891)"

func TestCheck(t *testing.T) {
	linux := rules{comment: zigClang, glibc: "2.41"}
	empty := t.TempDir()
	linked := t.TempDir()
	realTarget := filepath.Join(t.TempDir(), "glibc_2.42")
	if err := os.MkdirAll(realTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	gettidBytes, err := os.ReadFile("testdata/glibc_2.42/gettid")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realTarget, "gettid"), gettidBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, filepath.Join(linked, "lib")); err != nil {
		t.Fatal(err)
	}
	wasm := t.TempDir()
	if err := os.WriteFile(filepath.Join(wasm, "x.wasm"), []byte("\x00asm\x01\x00\x00\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	fat := t.TempDir()
	if err := os.WriteFile(filepath.Join(fat, "libmain.a"), fatArchive(t, "testdata/macos_12.0/main.o"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		dir  string
		r    rules
		want []string
	}{
		{"zig executable", "testdata/zig_exe", linux, nil},
		{"gcc object", "testdata/gcc_object", linux, []string{
			"main.o: built by 'GCC: (GNU) 16.2.0', not '" + zigClang + "'",
			"main.o: no object carries '" + zigClang + "'",
		}},
		{"glibc too new", "testdata/glibc_2.42", linux, []string{
			"gettid: needs GLIBC_2.42, newer than 2.41",
		}},
		{"glibc rule skipped", "testdata/glibc_2.42", rules{comment: zigClang}, nil},
		{"macos minos too old", "testdata/macos_12.0", rules{minos: "13.0"}, []string{
			"main.o: minos 12.0, not 13.0",
		}},
		{"macos minos matches", "testdata/macos_12.0", rules{minos: "12.0"}, nil},
		{"zig archive", "testdata/zig_archive", linux, nil},
		{"universal archive", fat, rules{minos: "13.0"}, []string{
			"libmain.a: minos 12.0, not 13.0",
		}},
		{"symlinked directory", linked, linux, []string{
			"lib/gettid: needs GLIBC_2.42, newer than 2.41",
		}},
		{"wasm module", wasm, linux, nil},
		{"empty directory", empty, linux, []string{
			empty + ": no ELF, Mach-O, ar or WebAssembly file to check",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := check(tc.dir, tc.r)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("check(%q) = %q, want %q", tc.dir, got, tc.want)
			}
		})
	}
}

func fatArchive(t *testing.T, path string) []byte {
	t.Helper()
	obj, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	fmt.Fprintf(&ar, "%-16s%-12s%-6s%-6s%-8s%-10d`\n", "main.o/", "0", "0", "0", "644", len(obj))
	ar.Write(obj)
	if len(obj)%2 == 1 {
		ar.WriteByte('\n')
	}
	const offset = 4096
	hdr := make([]byte, offset)
	binary.BigEndian.PutUint32(hdr, 0xcafebabe)
	binary.BigEndian.PutUint32(hdr[4:], 1)
	binary.BigEndian.PutUint32(hdr[8:], 0x01000007)
	binary.BigEndian.PutUint32(hdr[12:], 3)
	binary.BigEndian.PutUint32(hdr[16:], offset)
	binary.BigEndian.PutUint32(hdr[20:], uint32(ar.Len()))
	binary.BigEndian.PutUint32(hdr[24:], 12)
	return append(hdr, ar.Bytes()...)
}
