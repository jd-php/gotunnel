package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.2.0", "v0.1.0", true},
		{"v0.1.0", "v0.2.0", false},
		{"v0.10.0", "v0.9.9", true},
		{"v1.0.0", "v0.99.0", true},
		{"v0.2.0", "v0.2.0", false},
		{"v0.2.1", "v0.2.0-rc1", true},
		{"v0.2.0", "v0.2", false},
	}
	for _, c := range cases {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestExtract(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name, body string, typ byte) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: typ})
		tw.Write([]byte(body))
	}
	add("gotunnel_linux_amd64/", "", tar.TypeDir)
	add("gotunnel_linux_amd64/README.md", "readme", tar.TypeReg)
	add("gotunnel_linux_amd64/gotunnel", "binary", tar.TypeReg)
	tw.Close()
	gz.Close()

	got, err := extract(buf.Bytes(), "gotunnel")
	if err != nil || string(got) != "binary" {
		t.Fatalf("extract = %q, %v", got, err)
	}
	if _, err := extract(buf.Bytes(), "missing"); err == nil {
		t.Fatal("expected error for missing file")
	}
}
