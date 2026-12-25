package main

import (
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

const lcBuildVersion = 0x32

func magic(r io.ReaderAt, buf *[8]byte) string {
	b := buf[:]
	if _, err := r.ReadAt(b, 0); err != nil {
		return ""
	}
	switch {
	case b[0] == 0x7f && b[1] == 'E' && b[2] == 'L' && b[3] == 'F':
		return "elf"
	case (b[0] == 0xcf || b[0] == 0xce) && b[1] == 0xfa && b[2] == 0xed && b[3] == 0xfe,
		b[0] == 0xca && b[1] == 0xfe && b[2] == 0xba && b[3] == 0xbe:
		return "macho"
	case string(b) == "!<arch>\n":
		return "ar"
	case b[0] == 0x00 && b[1] == 'a' && b[2] == 's' && b[3] == 'm':
		return "wasm"
	}
	return ""
}

func (c *checker) checkArchive(name string, r io.ReaderAt, size int64) error {
	members, err := arMembers(r, size)
	if err != nil {
		return err
	}
	return c.checkMembers(name, members)
}

func (c *checker) checkMembers(name string, members []*io.SectionReader) error {
	var comments, minos []string
	isMacho := false
	for _, m := range members {
		switch magic(m, &c.magicBuf) {
		case "elf":
			ef, err := elf.NewFile(m)
			if err != nil {
				return err
			}
			mc, err := elfComments(ef)
			if err != nil {
				return err
			}
			comments = append(comments, mc...)
		case "macho":
			isMacho = true
			mm, err := machoMinos(m)
			if err != nil {
				return err
			}
			minos = append(minos, mm...)
		}
	}
	if isMacho {
		c.checkMinos(name, minos)
	} else {
		c.checkComments(name, comments)
	}
	return nil
}

const maxFatArches = 64

func fatArchives(r io.ReaderAt, buf *[8]byte) (parts []*io.SectionReader, ok bool) {
	hdr := buf[:]
	if _, err := r.ReadAt(hdr, 0); err != nil || binary.BigEndian.Uint32(hdr) != macho.MagicFat {
		return nil, false
	}
	n := binary.BigEndian.Uint32(hdr[4:])
	if n == 0 || n > maxFatArches {
		return nil, false
	}
	parts = make([]*io.SectionReader, 0, n)
	var arch [20]byte
	for i := range n {
		if _, err := r.ReadAt(arch[:], 8+int64(i)*20); err != nil {
			return nil, false
		}
		s := io.NewSectionReader(r, int64(binary.BigEndian.Uint32(arch[8:])), int64(binary.BigEndian.Uint32(arch[12:])))
		if magic(s, buf) != "ar" {
			return nil, false
		}
		parts = append(parts, s)
	}
	return parts, true
}

const maxArMembers = 65536

func arMembers(r io.ReaderAt, size int64) ([]*io.SectionReader, error) {
	var members []*io.SectionReader
	hdr := make([]byte, 60)
	for off := int64(8); off < size; {
		if len(members) >= maxArMembers {
			return nil, fmt.Errorf("ar archive exceeds maximum %d members", maxArMembers)
		}
		if _, err := r.ReadAt(hdr, off); err != nil {
			return nil, fmt.Errorf("ar member header at %d: %w", off, err)
		}
		if string(hdr[58:]) != "`\n" {
			return nil, fmt.Errorf("ar member header at %d: bad terminator", off)
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(hdr[48:58])), 10, 64)
		if err != nil || n < 0 || n > size-off-60 {
			return nil, fmt.Errorf("ar member header at %d: bad size %q", off, hdr[48:58])
		}
		start, length := off+60, n
		if name := strings.TrimSpace(string(hdr[:16])); strings.HasPrefix(name, "#1/") {
			nl, err := strconv.ParseInt(name[3:], 10, 64)
			if err != nil || nl < 0 || nl > n {
				return nil, fmt.Errorf("ar member header at %d: bad BSD name %q", off, name)
			}
			start, length = start+nl, length-nl
		}
		members = append(members, io.NewSectionReader(r, start, length))
		off += 60 + n + n%2
	}
	return members, nil
}

func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

func machoMinos(r io.ReaderAt) ([]string, error) {
	var files []*macho.File
	if ff, err := macho.NewFatFile(r); err == nil {
		for _, a := range ff.Arches {
			files = append(files, a.File)
		}
	} else if !errors.Is(err, macho.ErrNotFat) {
		return nil, err
	} else {
		f, err := macho.NewFile(r)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}

	var out []string
	for _, f := range files {
		for _, l := range f.Loads {
			raw := l.Raw()
			if len(raw) < 16 || f.ByteOrder.Uint32(raw) != lcBuildVersion {
				continue
			}
			v := f.ByteOrder.Uint32(raw[12:])
			s := fmt.Sprintf("%d.%d", v>>16, v>>8&0xff)
			if v&0xff != 0 {
				s += fmt.Sprintf(".%d", v&0xff)
			}
			out = append(out, s)
		}
	}
	return out, nil
}

func (c *checker) checkMinos(name string, minos []string) {
	if c.minos == "" {
		return
	}
	if len(minos) == 0 {
		c.fail(name, "has no LC_BUILD_VERSION")
		return
	}
	slices.Sort(minos)
	for _, v := range slices.Compact(minos) {
		if v != c.minos {
			c.fail(name, "minos %s, not %s", v, c.minos)
		}
	}
}
