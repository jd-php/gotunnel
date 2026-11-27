package main

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// interactive asks for the local site, server domain and subdomain, showing a
// default for each in brackets; pressing Enter accepts it. The server and
// token are remembered for next time.
func interactive(server, sub, token *string, target **url.URL) error {
	in := bufio.NewReader(os.Stdin)
	ask := func(label, def string) (string, error) {
		if def != "" {
			fmt.Printf("  %-11s[%s]: ", label, def)
		} else {
			fmt.Printf("  %-11s: ", label)
		}
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return "", fmt.Errorf("no input")
		}
		if v := strings.TrimSpace(line); v != "" {
			return v, nil
		}
		return def, nil
	}
	fmt.Println()

	// Local site: default to <current dir>.test if it resolves.
	def := ""
	if *target != nil {
		def = (*target).String()
	} else if u, err := detectSite(); err == nil {
		def = u.String()
	}
	for {
		v, err := ask("Local site", def)
		if err != nil {
			return err
		}
		if v == "" {
			fmt.Println("    enter a port, host or URL (e.g. 8000 or myapp.test)")
			continue
		}
		u, err := parseTarget(v)
		if err != nil {
			fmt.Println("   ", err)
			continue
		}
		*target = u
		break
	}

	// Server domain: flag/env, else the last one used.
	def = *server
	if def == "" {
		def = loadConfig("server")
	}
	for *server = ""; *server == ""; {
		v, err := ask("Domain", def)
		if err != nil {
			return err
		}
		*server = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "wss://"), "/")
		if *server == "" {
			fmt.Println("    the domain your gotunnel-server runs on, e.g. example.com")
		}
	}
	saveConfig("server", *server)

	// Subdomain: flag, else the current folder name; empty means random.
	def = *sub
	if def == "" {
		def = folderSubdomain()
	}
	v, err := ask("Subdomain", def)
	if err != nil {
		return err
	}
	*sub = strings.ToLower(v)

	if *token == "" {
		*token = loadToken()
	}
	if *token == "" {
		v, err := ask("Token", "")
		if err != nil {
			return err
		}
		*token = v
		if v != "" {
			if err := writeToken(v); err == nil {
				fmt.Println("    token saved to", tokenPath())
			}
		}
	}
	return nil
}

var nonSubdomain = regexp.MustCompile(`[^a-z0-9-]+`)

// folderSubdomain turns the current directory name into a valid subdomain.
func folderSubdomain() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	s := nonSubdomain.ReplaceAllString(strings.ToLower(filepath.Base(cwd)), "-")
	s = strings.Trim(s, "-")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	return s
}

func configPath(name string) string { return filepath.Join(filepath.Dir(tokenPath()), name) }

func loadConfig(name string) string {
	b, _ := os.ReadFile(configPath(name))
	return strings.TrimSpace(string(b))
}

func saveConfig(name, v string) {
	p := configPath(name)
	if os.MkdirAll(filepath.Dir(p), 0o700) == nil {
		os.WriteFile(p, []byte(v+"\n"), 0o600)
	}
}
