package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformOf(t *testing.T) {
	var overrides platformFlag
	if err := overrides.Set("custom-*=darwin-arm64"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"go1.28.99-d5.20261219.2.linux-amd64.tar.gz":             "linux-amd64",
		"quickjs-v0.18.0-d5.20261219.2.wasi-wasm32.tar.gz":       "wasi-wasm32",
		"custom-archive.tar.gz":                                  "darwin-arm64",
		"mpfr-4.2.2-gmp-6.3.0-d5.20261219.1.darwin-arm64.tar.gz": "darwin-arm64",
	} {
		got, err := platformOf(name, overrides)
		if err != nil || got != want {
			t.Errorf("platformOf(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := platformOf("x.linux-amd64.darwin-arm64.tar.gz", nil); err == nil {
		t.Error("platformOf accepted a name holding two platforms")
	}
	if _, err := platformOf("latest.yml", nil); err == nil {
		t.Error("platformOf(latest.yml) without --platform succeeded")
	}
}

func TestManifestRequestRequiresExplicitSpotFlags(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "buf-v1.76.0-d5.20261219.1.linux-amd64.tar.gz")
	writeFile(t, dir, filepath.Base(file), "x")

	spotReq, err := manifestRequest(signOptions{
		Tag:     "buf-v1.76.0-d5.20261219.1-g494aebd61",
		Product: "tip-buf",
		Commit:  strings.Repeat("b", 40),
		RunID:   "42/1",
	}, []string{file})
	if err != nil {
		t.Fatalf("manifestRequest(spot): %v", err)
	}
	if spotReq.Release != "r20261219.1" || spotReq.RunID != "42/1" || spotReq.Artifacts[0].Product != "tip-buf" {
		t.Errorf("spotReq = %+v", spotReq)
	}

	if _, err := manifestRequest(signOptions{Tag: "buf-v1.76.0-d5.20261219.1-g494aebd61"}, []string{file}); err == nil {
		t.Error("manifestRequest accepted missing --product/--commit/--run-id")
	}
}

func TestSignWithTokenFile(t *testing.T) {
	dir := t.TempDir()
	archive := "quickjs-v0.18.0-d5.20261219.2.wasi-wasm32.tar.gz"
	writeFile(t, dir, archive, "archive bytes")
	tokFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokFile, []byte("spot-bearer-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := fileSHA256(filepath.Join(dir, archive))
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("a", 40)
	envelope := `{"format":"d5.manifest-attestation.v1","release":"r20261219.2","commit":"` + commit + `","run_id":"99/1","artifacts":[{"product":"tip-quickjs","file":"` + archive + `","platform":"wasi-wasm32","sha256":"` + sum + `"}]}` + "\n"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req signManifestRequest
		if r.URL.Path != signManifestPath || r.Header.Get("Authorization") != "" ||
			json.NewDecoder(r.Body).Decode(&req) != nil || req.Key != "spot-bearer-token" ||
			req.Release != "r20261219.2" || req.Artifacts[0].Product != "tip-quickjs" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		resp, _ := json.Marshal(map[string]any{"manifestEnvelope": []byte(envelope)})
		_, _ = io.WriteString(w, xssiPrefix+string(resp))
	}))
	defer srv.Close()
	prevTransport := signHTTPTransport
	signHTTPTransport = srv.Client().Transport
	t.Cleanup(func() { signHTTPTransport = prevTransport })

	out := filepath.Join(t.TempDir(), "attestation.d5.json")
	err = sign(signOptions{
		Server:    srv.URL,
		Tag:       "quickjs-v0.18.0-d5.20261219.2-gd7215b0ad",
		Out:       out,
		Product:   "tip-quickjs",
		Commit:    strings.Repeat("a", 40),
		RunID:     "99/1",
		TokenFile: tokFile,
	}, []string{filepath.Join(dir, archive)})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	if string(data) != envelope {
		t.Errorf("attestation.d5.json = %q, want %q", data, envelope)
	}
}

func TestCheckManifest(t *testing.T) {
	req := signManifestRequest{
		Release: "r20261219.2",
		Commit:  strings.Repeat("a", 40),
		RunID:   "99/1",
		Artifacts: []signArtifact{
			{Product: "tip-go", File: "a.linux-amd64.tar.gz", Platform: "linux-amd64", SHA256: "1"},
			{Product: "tip-go", File: "b.linux-arm64.tar.gz", Platform: "linux-arm64", SHA256: "2"},
		},
	}
	entry := func(product, file, platform, sum string) string {
		return `{"product":"` + product + `","file":"` + file + `","platform":"` + platform + `","sha256":"` + sum + `"}`
	}
	manifest := func(rel, commit, runID string, entries ...string) []byte {
		return []byte(`{"release":"` + rel + `","commit":"` + commit + `","run_id":"` + runID + `","artifacts":[` + strings.Join(entries, ",") + `]}`)
	}
	eA := entry("tip-go", "a.linux-amd64.tar.gz", "linux-amd64", "1")
	eB := entry("tip-go", "b.linux-arm64.tar.gz", "linux-arm64", "2")
	if err := checkManifest(req, manifest(req.Release, req.Commit, req.RunID, eB, eA)); err != nil {
		t.Errorf("valid manifest refused: %v", err)
	}
	for name, envelope := range map[string][]byte{
		"missing file":   manifest(req.Release, req.Commit, req.RunID, eA),
		"wrong sum":      manifest(req.Release, req.Commit, req.RunID, eA, entry("tip-go", "b.linux-arm64.tar.gz", "linux-arm64", "9")),
		"wrong product":  manifest(req.Release, req.Commit, req.RunID, eA, entry("tip-other", "b.linux-arm64.tar.gz", "linux-arm64", "2")),
		"wrong platform": manifest(req.Release, req.Commit, req.RunID, eA, entry("tip-go", "b.linux-arm64.tar.gz", "darwin-arm64", "2")),
		"wrong release":  manifest("r20261219.9", req.Commit, req.RunID, eA, eB),
		"wrong commit":   manifest(req.Release, strings.Repeat("b", 40), req.RunID, eA, eB),
		"wrong run_id":   manifest(req.Release, req.Commit, "100/1", eA, eB),
		"not JSON":       []byte("not json"),
	} {
		if err := checkManifest(req, envelope); err == nil {
			t.Errorf("checkManifest accepted %s", name)
		}
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSigningToken(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.tok")
	if err := os.WriteFile(good, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := signingToken(good)
	if err != nil || got != "secret-token" {
		t.Fatalf("signingToken(good) = (%q, %v); want (secret-token, nil)", got, err)
	}

	link := filepath.Join(dir, "link.tok")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if _, err := signingToken(link); err == nil {
		t.Error("signingToken accepted symlink")
	}

	loose := filepath.Join(dir, "loose.tok")
	if err := os.WriteFile(loose, []byte("secret-token\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := signingToken(loose); err == nil {
		t.Error("signingToken accepted world-readable file")
	}
}
