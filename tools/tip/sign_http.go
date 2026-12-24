package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func signingToken(tokenFile string) (string, error) {
	if strings.TrimSpace(tokenFile) == "" {
		return "", errors.New("--token-file is required")
	}
	fi, err := os.Lstat(tokenFile)
	if err != nil {
		return "", fmt.Errorf("read --token-file: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return "", errors.New("--token-file must be a regular non-symlink file")
	}
	f, err := os.Open(tokenFile)
	if err != nil {
		return "", fmt.Errorf("read --token-file: %w", err)
	}
	defer f.Close()
	openInfo, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("stat --token-file: %w", err)
	}
	if !openInfo.Mode().IsRegular() || openInfo.Mode().Perm()&0o077 != 0 {
		return "", errors.New("--token-file must be a regular owner-only file (mode 0400/0600)")
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return "", fmt.Errorf("read --token-file: %w", err)
	}
	defer clear(b)
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", errors.New("--token-file is empty")
	}
	return tok, nil
}

func validateSigningServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid signing server URL %q", raw)
	}
	host := strings.ToLower(u.Hostname())
	isLoopback := host == "127.0.0.1" || host == "::1" || host == "localhost"
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback) {
		return "", fmt.Errorf("signing server URL %q must use https", raw)
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

func signManifest(server, token string, req signManifestRequest) (signManifestResponse, error) {
	baseURL, err := validateSigningServer(server)
	if err != nil {
		return signManifestResponse{}, err
	}
	req.Key = token
	payload, err := json.Marshal(req)
	if err != nil {
		return signManifestResponse{}, err
	}
	hreq, err := http.NewRequest(http.MethodPost, baseURL+signManifestPath, bytes.NewReader(payload))
	if err != nil {
		return signManifestResponse{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Connect-Protocol-Version", "1")
	body, err := doHTTP(hreq)
	if err != nil {
		return signManifestResponse{}, fmt.Errorf("SignManifest: %w", err)
	}
	var resp signManifestResponse
	if err := json.Unmarshal(bytes.TrimPrefix(body, []byte(xssiPrefix)), &resp); err != nil {
		return signManifestResponse{}, fmt.Errorf("SignManifest: decode response: %w", err)
	}
	return resp, nil
}

func doHTTP(req *http.Request) ([]byte, error) {
	client := &http.Client{
		Timeout: time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are not allowed")
		},
	}
	var last error
	for attempt := range 3 {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 10 * time.Second)
			if req.GetBody != nil {
				b, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				req.Body = b
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			last = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return body, nil
		}
		last = fmt.Errorf("%s answered %s: %s", req.URL.Host, resp.Status, bytes.TrimSpace(bytes.TrimPrefix(body, []byte(xssiPrefix))))
		if resp.StatusCode < 500 {
			return nil, last
		}
	}
	return nil, last
}
