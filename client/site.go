package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// detectSite maps the current directory to a local dev site, <dir>.<tld>,
// without depending on any particular tool (lerd, Herd, Valet, …).
// HTTPS is used when the site answers TLS on 443, otherwise HTTP.
func detectSite(tld string) (*url.URL, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	host := strings.ToLower(filepath.Base(cwd)) + "." + strings.TrimPrefix(first(os.Getenv("GOTUNNEL_TLD"), tld, "test"), ".")
	if _, err := net.LookupHost(host); err != nil {
		return nil, fmt.Errorf("no target given and %s doesn't resolve; pass a port, host or URL", host)
	}
	scheme := "http"
	if servesTLS(host) {
		scheme = "https"
	}
	return &url.URL{Scheme: scheme, Host: host}, nil
}

func servesTLS(host string) bool {
	d := &net.Dialer{Timeout: 2 * time.Second}
	c, err := tls.DialWithDialer(d, "tcp", net.JoinHostPort(host, "443"), &tls.Config{InsecureSkipVerify: true, ServerName: host})
	if err != nil {
		return false
	}
	c.Close()
	return true
}
