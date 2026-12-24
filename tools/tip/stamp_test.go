package main

import (
	"strings"
	"testing"
)

func TestBuildStamp(t *testing.T) {
	goStamp, err := buildStamp("go", "go1.28.99", "6b5c4f5c455ced01bb9f1c8ac4037f1c6c39b837", "169420", "a7fa3bf79aa409c9", "20261219", 2)
	if err != nil {
		t.Fatalf("buildStamp(go): %v", err)
	}
	if goStamp.Release != "r20261219.2" || goStamp.Version != "go1.28.99-d5.20261219.2" ||
		goStamp.Tag != "go1.28.99-d5.20261219.2-g6b5c4f5c4" || goStamp.CL != "cl/169420" || goStamp.Rev != "a7fa3bf79aa409c9" {
		t.Errorf("goStamp = %+v", goStamp)
	}

	bufStamp, err := buildStamp("buf", "v1.76.0", "494aebd61a97f37ecc89458445b1a659d9d23633", "cl/169421", "", "20261219", 1)
	if err != nil {
		t.Fatalf("buildStamp(buf): %v", err)
	}
	if bufStamp.Tag != "buf-v1.76.0-d5.20261219.1-g494aebd61" || bufStamp.CL != "cl/169421" || bufStamp.Rev != "dirty" {
		t.Errorf("bufStamp = %+v", bufStamp)
	}

	for _, tc := range []struct {
		name string
		fn   func() (BuildStamp, error)
		want string
	}{
		{"bad date", func() (BuildStamp, error) { return buildStamp("buf", "v1", "", "", "", "2026-12-19", 1) }, "YYYYMMDD"},
		{"bad seq", func() (BuildStamp, error) { return buildStamp("buf", "v1", "", "", "", "20261219", 0) }, "must be >= 1"},
		{"bad cl", func() (BuildStamp, error) { return buildStamp("buf", "v1", "", "cl/abc", "", "20261219", 1) }, "numeric CL"},
		{"bad rev", func() (BuildStamp, error) { return buildStamp("buf", "v1", "", "", "not-hex", "20261219", 1) }, "lowercase hex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.fn(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}
