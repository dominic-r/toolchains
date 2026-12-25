package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	wasmImportSection = 2
	wasmExportSection = 7
	maxWasmBytes      = 64 << 20
)

func runWasm(args []string) int {
	fl := flag.NewFlagSet("wasm", flag.ExitOnError)
	exportsFlag := fl.String("exports", "", "comma-separated required WASM export names")
	importsFlag := fl.String("imports", "", "comma-separated allowed WASM import module names")
	_ = fl.Parse(args)
	if fl.NArg() != 1 {
		usage()
	}
	if err := checkWasmFile(fl.Arg(0), splitNonEmpty(*exportsFlag), splitNonEmpty(*importsFlag)); err != nil {
		fmt.Fprintln(os.Stderr, "tip wasm:", err)
		return 1
	}
	return 0
}

func splitNonEmpty(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func checkWasmFile(path string, wantExports, allowedImports []string) error {
	if len(wantExports) == 0 && len(allowedImports) == 0 {
		return errors.New("require --exports, --imports, or both")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	module, err := io.ReadAll(io.LimitReader(f, maxWasmBytes+1))
	if err != nil {
		return err
	}
	if int64(len(module)) > maxWasmBytes {
		return fmt.Errorf("%s exceeds %d byte limit", path, maxWasmBytes)
	}
	return checkWasmModule(module, wantExports, allowedImports)
}

func checkWasmModule(module []byte, wantExports, allowedImports []string) error {
	exports, imports, err := wasmInterface(module)
	if err != nil {
		return err
	}
	exportSet := make(map[string]struct{}, len(exports))
	for _, name := range exports {
		exportSet[name] = struct{}{}
	}
	var problems []string
	for _, name := range wantExports {
		if _, ok := exportSet[name]; !ok {
			problems = append(problems, "no export "+name)
		}
	}
	if len(allowedImports) > 0 {
		allowed := make(map[string]struct{}, len(allowedImports))
		for _, m := range allowedImports {
			allowed[m] = struct{}{}
		}
		reported := make(map[string]struct{})
		for _, m := range imports {
			if _, ok := allowed[m]; ok {
				continue
			}
			if _, dup := reported[m]; dup {
				continue
			}
			reported[m] = struct{}{}
			problems = append(problems, "imports from "+m)
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// wasmInterface returns the names a WebAssembly module exports and the module name of each import.
func wasmInterface(module []byte) (exports, imports []string, err error) {
	r := &wasmReader{b: module}
	if !bytes.HasPrefix(module, []byte("\x00asm\x01\x00\x00\x00")) {
		return nil, nil, errors.New("not a WebAssembly 1.0 module")
	}
	r.off = 8
	for r.off < len(r.b) {
		id := r.byte()
		size := r.uint()
		if r.err != nil {
			break
		}
		end := r.off + int(size)
		if size > uint64(len(r.b)-r.off) {
			return nil, nil, fmt.Errorf("section %d at %d overruns the module", id, r.off)
		}
		sec := &wasmReader{b: r.b[r.off:end]}
		r.off = end
		switch id {
		case wasmImportSection:
			n := sec.uint()
			if sec.err != nil {
				return nil, nil, sec.err
			}
			if n > uint64(len(sec.b)-sec.off) {
				return nil, nil, fmt.Errorf("import section count %d exceeds %d remaining bytes", n, len(sec.b)-sec.off)
			}
			for ; n > 0 && sec.err == nil; n-- {
				imports = append(imports, sec.name())
				sec.name()
				sec.importDesc()
			}
			if sec.err == nil && sec.off != len(sec.b) {
				return nil, nil, fmt.Errorf("section %d ends at %d, not %d", id, sec.off, len(sec.b))
			}
			r.err = sec.err
		case wasmExportSection:
			n := sec.uint()
			if sec.err != nil {
				return nil, nil, sec.err
			}
			if n > uint64(len(sec.b)-sec.off) {
				return nil, nil, fmt.Errorf("export section count %d exceeds %d remaining bytes", n, len(sec.b)-sec.off)
			}
			for ; n > 0 && sec.err == nil; n-- {
				exports = append(exports, sec.name())
				sec.byte()
				sec.uint()
			}
			if sec.err == nil && sec.off != len(sec.b) {
				return nil, nil, fmt.Errorf("section %d ends at %d, not %d", id, sec.off, len(sec.b))
			}
			r.err = sec.err
		}
		if r.err != nil {
			break
		}
	}
	return exports, imports, r.err
}

type wasmReader struct {
	b   []byte
	off int
	err error
}

func (r *wasmReader) byte() byte {
	if r.err != nil {
		return 0
	}
	if r.off >= len(r.b) {
		r.err = errors.New("unexpected end of module")
		return 0
	}
	r.off++
	return r.b[r.off-1]
}

func (r *wasmReader) uint() uint64 {
	var v uint64
	for shift := 0; shift < 64; shift += 7 {
		b := r.byte()
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v
		}
	}
	if r.err == nil {
		r.err = fmt.Errorf("integer at %d is too long", r.off)
	}
	return 0
}

func (r *wasmReader) name() string {
	n := r.uint()
	if r.err != nil {
		return ""
	}
	if n > uint64(len(r.b)-r.off) {
		r.err = fmt.Errorf("name at %d overruns the module", r.off)
		return ""
	}
	r.off += int(n)
	return string(r.b[r.off-int(n) : r.off])
}

func (r *wasmReader) importDesc() {
	switch kind := r.byte(); kind {
	case 0x00:
		r.uint()
	case 0x01:
		r.byte()
		r.limits()
	case 0x02:
		r.limits()
	case 0x03:
		r.byte()
		r.byte()
	case 0x04:
		r.byte()
		r.uint()
	default:
		if r.err == nil {
			r.err = fmt.Errorf("import kind %#x at %d", kind, r.off-1)
		}
	}
}

func (r *wasmReader) limits() {
	flags := r.byte()
	r.uint()
	if flags&1 != 0 {
		r.uint()
	}
}
