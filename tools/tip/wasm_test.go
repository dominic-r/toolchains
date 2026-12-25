package main

import (
	"slices"
	"strings"
	"testing"
)

func wasmModule(imports [][2]string, exports []string) []byte {
	vec := func(items ...[]byte) []byte {
		out := []byte{byte(len(items))}
		for _, it := range items {
			out = append(out, it...)
		}
		return out
	}
	name := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	section := func(id byte, body []byte) []byte { return append([]byte{id, byte(len(body))}, body...) }

	m := []byte("\x00asm\x01\x00\x00\x00")
	m = append(m, section(1, vec([]byte{0x60, 0, 0}))...)
	var imps [][]byte
	for _, imp := range imports {
		imps = append(imps, slices.Concat(name(imp[0]), name(imp[1]), []byte{0x00, 0}))
	}
	imps = append(imps, slices.Concat(name("env"), name("memory"), []byte{0x02, 1, 1, 2}))
	m = append(m, section(2, vec(imps...))...)
	var exps [][]byte
	for _, e := range exports {
		exps = append(exps, slices.Concat(name(e), []byte{0x00, 0}))
	}
	return append(m, section(7, vec(exps...))...)
}

func TestWasmInterface(t *testing.T) {
	module := wasmModule([][2]string{{"wasi_snapshot_preview1", "fd_write"}}, []string{"malloc", "free"})
	exports, imports, err := wasmInterface(module)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"malloc", "free"}; !slices.Equal(exports, want) {
		t.Errorf("exports = %q, want %q", exports, want)
	}
	if want := []string{"wasi_snapshot_preview1", "env"}; !slices.Equal(imports, want) {
		t.Errorf("imports = %q, want %q", imports, want)
	}

	for _, tc := range []struct {
		name   string
		module []byte
		want   string
	}{
		{"not wasm", []byte("\x7fELF\x02\x01\x01\x00"), "not a WebAssembly 1.0 module"},
		{"truncated", module[:len(module)-3], "overruns the module"},
		{"section longer than its contents", append(module[:len(module):len(module)], 0x07, 2, 0, 0), "ends at"},
		{"export count exceeds section size", append([]byte("\x00asm\x01\x00\x00\x00"), 0x07, 2, 0x7f, 0x00, 0x00, 0x00, 0x00, 0x00), "exceeds"},
		{"import count exceeds section size", append([]byte("\x00asm\x01\x00\x00\x00"), 0x02, 2, 0x7f, 0x00, 0x00, 0x00, 0x00, 0x00), "exceeds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := wasmInterface(tc.module); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("wasmInterface: error %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestCheckWasmModule(t *testing.T) {
	module := wasmModule([][2]string{{"wasi_snapshot_preview1", "fd_write"}}, []string{"malloc", "free"})
	if err := checkWasmModule(module, []string{"malloc", "free"}, []string{"wasi_snapshot_preview1", "env"}); err != nil {
		t.Fatalf("checkWasmModule valid: %v", err)
	}
	if err := checkWasmModule(module, []string{"malloc", "missing"}, []string{"wasi_snapshot_preview1"}); err == nil ||
		!strings.Contains(err.Error(), "no export missing") || !strings.Contains(err.Error(), "imports from env") {
		t.Errorf("checkWasmModule invalid = %v; want missing export + disallowed import", err)
	}
}
