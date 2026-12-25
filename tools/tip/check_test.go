package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestElfCommentsSizeLimit(t *testing.T) {
	// Build a minimal ELF64 relocatable object whose .comment section header declares size > maxCommentBytes.
	shstrtab := []byte("\x00.shstrtab\x00.comment\x00")
	const (
		ehdrSize = 64
		shdrSize = 64
		shstrOff = ehdrSize
	)
	shoff := uint64(shstrOff + len(shstrtab))
	shoff = (shoff + 7) &^ 7
	buf := make([]byte, shoff+3*shdrSize)
	copy(buf[0:4], "\x7fELF")
	buf[4] = byte(elf.ELFCLASS64)
	buf[5] = byte(elf.ELFDATA2LSB)
	buf[6] = byte(elf.EV_CURRENT)
	binary.LittleEndian.PutUint16(buf[16:18], uint16(elf.ET_REL))
	binary.LittleEndian.PutUint16(buf[18:20], uint16(elf.EM_X86_64))
	binary.LittleEndian.PutUint32(buf[20:24], uint32(elf.EV_CURRENT))
	binary.LittleEndian.PutUint64(buf[40:48], shoff)
	binary.LittleEndian.PutUint16(buf[52:54], ehdrSize)
	binary.LittleEndian.PutUint16(buf[58:60], shdrSize)
	binary.LittleEndian.PutUint16(buf[60:62], 3)
	binary.LittleEndian.PutUint16(buf[62:64], 1)
	copy(buf[shstrOff:], shstrtab)

	// Section 1: .shstrtab
	s1 := buf[shoff+shdrSize:]
	binary.LittleEndian.PutUint32(s1[0:4], 1)
	binary.LittleEndian.PutUint32(s1[4:8], uint32(elf.SHT_STRTAB))
	binary.LittleEndian.PutUint64(s1[24:32], shstrOff)
	binary.LittleEndian.PutUint64(s1[32:40], uint64(len(shstrtab)))

	// Section 2: .comment with oversized header
	s2 := buf[shoff+2*shdrSize:]
	binary.LittleEndian.PutUint32(s2[0:4], 11)
	binary.LittleEndian.PutUint32(s2[4:8], uint32(elf.SHT_PROGBITS))
	binary.LittleEndian.PutUint64(s2[24:32], shstrOff)
	binary.LittleEndian.PutUint64(s2[32:40], maxCommentBytes+1)

	ef, err := elf.NewFile(bytes.NewReader(buf))
	if err != nil {
		t.Fatalf("elf.NewFile: %v", err)
	}
	if _, err := elfComments(ef); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("elfComments(oversized) = %v; want size limit error", err)
	}
}

func BenchmarkMagic(b *testing.B) {
	r := bytes.NewReader([]byte("\x7fELF\x02\x01\x01\x00"))
	var buf [8]byte
	b.ReportAllocs()
	for b.Loop() {
		if got := magic(r, &buf); got != "elf" {
			b.Fatalf("magic = %q", got)
		}
	}
}

func BenchmarkCheckLinking(b *testing.B) {
	ef, err := elf.Open("testdata/zig_exe/main")
	if err != nil {
		b.Fatal(err)
	}
	defer ef.Close()
	c := &checker{rules: rules{glibc: "2.41"}, shipped: map[string]bool{}}
	b.ReportAllocs()
	for b.Loop() {
		c.problems = c.problems[:0]
		if err := c.checkLinking("main", ef); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckDir(b *testing.B) {
	elfBytes, err := os.ReadFile("testdata/zig_exe/main")
	if err != nil {
		b.Fatal(err)
	}
	dir := b.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "main"), elfBytes, 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range 10 {
		sub := filepath.Join(dir, fmt.Sprintf("lib/mod%d", i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			b.Fatal(err)
		}
		for j := range 20 {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%d.txt", j)), []byte("hello world"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	r := rules{comment: zigClang, glibc: "2.41"}
	b.ResetTimer()
	b.ReportAllocs()
	for b.Loop() {
		if p, err := check(dir, r); err != nil || len(p) != 0 {
			b.Fatalf("check = (%v, %v)", p, err)
		}
	}
}
