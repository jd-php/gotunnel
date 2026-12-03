package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// version is set at release time with -ldflags "-X main.version=v1.2.3".
var version = "dev"

const repoURL = "https://github.com/jd-php/gotunnel"

var httpClient = &http.Client{Timeout: 60 * time.Second}

// latestVersion reads the newest release tag from the redirect of
// /releases/latest, which avoids GitHub's API rate limits.
func latestVersion() (string, error) {
	c := *httpClient
	c.Timeout = 10 * time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Head(repoURL + "/releases/latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	tag := filepath.Base(resp.Header.Get("Location"))
	if !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("no release found (%s)", resp.Status)
	}
	return tag, nil
}

// newer reports whether version a is newer than b (both "vX.Y.Z").
func newer(a, b string) bool {
	pa, pb := semver(a), semver(b)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func semver(v string) [3]int {
	var out [3]int
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "-")
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// selfUpdate replaces the running binary with the latest release for this
// OS and architecture, after checking it against the release's checksums.
func selfUpdate() error {
	latest, err := latestVersion()
	if err != nil {
		return fmt.Errorf("checking for updates: %w", err)
	}
	if version != "dev" && !newer(latest, version) {
		fmt.Printf("gotunnel %s is up to date\n", version)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}

	asset := fmt.Sprintf("gotunnel_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	base := repoURL + "/releases/download/" + latest + "/"
	fmt.Printf("updating gotunnel %s → %s\n", version, latest)

	sums, err := fetch(base + "checksums.txt")
	if err != nil {
		return err
	}
	want := ""
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == asset {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("%s has no build for %s/%s", latest, runtime.GOOS, runtime.GOARCH)
	}
	archive, err := fetch(base + asset)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(archive); hex.EncodeToString(sum[:]) != want {
		return errors.New("checksum mismatch: download is corrupt or was tampered with; not installing")
	}
	bin, err := extract(archive, "gotunnel")
	if err != nil {
		return err
	}

	// Write next to the current binary, then rename over it: atomic, and a
	// running binary can be replaced this way on macOS and Linux.
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".gotunnel-update-*")
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("no permission to write to %s; run: sudo gotunnel update", filepath.Dir(exe))
		}
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		return err
	}
	fmt.Printf("updated %s to %s\n", exe, latest)
	return nil
}

func fetch(url string) ([]byte, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 100<<20))
}

// extract returns the file called name from a .tar.gz archive.
func extract(archive []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(strings.NewReader(string(archive)))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("%s not found in archive", name)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == name {
			return io.ReadAll(io.LimitReader(tr, 100<<20))
		}
	}
}

// updateMessage returns a one-line notice if a newer release exists. It
// checks GitHub at most once a day, remembering the answer in the config folder.
func updateMessage(cfg *config) string {
	if version == "dev" || cfg.get("update_check") == "false" {
		return ""
	}
	stamp := filepath.Join(configDir(), "latest-version")
	latest := ""
	if fi, err := os.Stat(stamp); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
		b, _ := os.ReadFile(stamp)
		latest = strings.TrimSpace(string(b))
	} else if v, err := latestVersion(); err == nil {
		latest = v
		os.MkdirAll(configDir(), 0o700)
		os.WriteFile(stamp, []byte(v+"\n"), 0o600)
	}
	if latest != "" && newer(latest, version) {
		return fmt.Sprintf("  Update available: %s (you have %s). Run: gotunnel update\n\n", latest, version)
	}
	return ""
}
