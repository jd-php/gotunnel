package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"
)

// config is ~/.config/gotunnel/config: "key = value" lines, "#" comments.
// Flags and environment variables override it.
//
//	server      = example.com   tunnel server domain
//	token       = ...           auth token
//	tld         = test          TLD for <current dir>.<tld> site detection
//	host_header =               see -host-header
//	qr          = true          print a QR code of the public URL
type config struct {
	path   string
	values map[string]string
}

var configKeys = []string{"server", "token", "tld", "host_header", "qr"}

// configDir is $XDG_CONFIG_HOME/gotunnel, else ~/.config/gotunnel, on every
// OS (os.UserConfigDir would pick ~/Library/Application Support on macOS).
func configDir() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "gotunnel")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".config", "gotunnel")
}

func loadConfig() (*config, error) {
	c := &config{path: filepath.Join(configDir(), "config"), values: map[string]string{}}
	f, err := os.Open(c.path)
	if os.IsNotExist(err) {
		c.migrate()
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: expected key = value", c.path, n)
		}
		c.values[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return c, sc.Err()
}

// migrate folds the separate token and server files used by older versions
// into the config file.
func (c *config) migrate() {
	moved := false
	for _, k := range []string{"token", "server"} {
		old := filepath.Join(configDir(), k)
		if b, err := os.ReadFile(old); err == nil {
			if v := strings.TrimSpace(string(b)); v != "" {
				c.values[k] = v
				moved = true
			}
		}
	}
	if moved && c.save() == nil {
		os.Remove(filepath.Join(configDir(), "token"))
		os.Remove(filepath.Join(configDir(), "server"))
	}
}

func (c *config) get(k string) string { return c.values[k] }

func (c *config) set(k, v string) error {
	c.values[k] = v
	return c.save()
}

// save rewrites the file with the known keys first, then any others.
func (c *config) save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# gotunnel client config. Flags and GOTUNNEL_* environment variables override these.\n")
	seen := map[string]bool{}
	for _, k := range configKeys {
		seen[k] = true
		if v, ok := c.values[k]; ok {
			fmt.Fprintf(&b, "%s = %s\n", k, v)
		}
	}
	for k, v := range c.values {
		if !seen[k] {
			fmt.Fprintf(&b, "%s = %s\n", k, v)
		}
	}
	return os.WriteFile(c.path, []byte(b.String()), 0o600)
}

func isTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
