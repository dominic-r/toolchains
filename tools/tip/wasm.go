package main

import (
	"bytes"
	"errors"
	"fmt"
)

const (
	wasmImportSection = 2
	wasmExportSection = 7
)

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
		switch id {
		case wasmImportSection:
			for n := r.uint(); n > 0 && r.err == nil; n-- {
				imports = append(imports, r.name())
				r.name()
				r.importDesc()
			}
		case wasmExportSection:
			for n := r.uint(); n > 0 && r.err == nil; n-- {
				exports = append(exports, r.name())
				r.byte()
				r.uint()
			}
		default:
			r.off = end
		}
		if r.err == nil && r.off != end {
			r.err = fmt.Errorf("section %d ends at %d, not %d", id, r.off, end)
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
