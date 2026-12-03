package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var stdin = bufio.NewReader(os.Stdin)

// ask prints a prompt with the default in brackets; Enter accepts it.
func ask(label, def string) (string, error) {
	if def != "" {
		fmt.Printf("  %-11s[%s]: ", label, def)
	} else {
		fmt.Printf("  %-11s: ", label)
	}
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no input")
	}
	if v := strings.TrimSpace(line); v != "" {
		return v, nil
	}
	return def, nil
}

// askRequired repeats the prompt until it gets a non-empty answer.
func askRequired(label, def, hint string) (string, error) {
	for {
		v, err := ask(label, def)
		if err != nil || v != "" {
			return v, err
		}
		fmt.Println("   ", hint)
	}
}

func askServer(def string) (string, error) {
	v, err := askRequired("Domain", def, "the domain your gotunnel-server runs on, e.g. example.com")
	v = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "wss://"), "/")
	return v, err
}

// firstRun asks for whatever the config is missing to connect (token, and
// the server if none is set) and saves it.
func firstRun(cfg *config, server, token *string) error {
	fmt.Printf("\n  No token configured yet. It will be saved to %s\n\n", cfg.path)
	if *server == "" {
		v, err := askServer(defaultServer)
		if err != nil {
			return err
		}
		*server = v
		if err := cfg.set("server", v); err != nil {
			return err
		}
	}
	v, err := askRequired("Token", "", "ask your server admin for one (openssl rand -hex 24 on the server)")
	if err != nil {
		return err
	}
	*token = v
	if err := cfg.set("token", v); err != nil {
		return err
	}
	fmt.Println()
	return nil
}

// interactive asks for the local site, server domain and subdomain. The
// domain chosen becomes the new default in the config.
func interactive(cfg *config, server, sub *string, target **url.URL) error {
	fmt.Println()

	// Local site: default to <current dir>.<tld> if it resolves.
	def := ""
	if *target != nil {
		def = (*target).String()
	} else if u, err := detectSite(cfg.get("tld")); err == nil {
		def = u.String()
	}
	for {
		v, err := askRequired("Local site", def, "enter a port, host or URL (e.g. 8000 or myapp.test)")
		if err != nil {
			return err
		}
		u, err := parseTarget(v)
		if err != nil {
			fmt.Println("   ", err)
			continue
		}
		*target = u
		break
	}

	v, err := askServer(first(*server, defaultServer))
	if err != nil {
		return err
	}
	if v != cfg.get("server") {
		cfg.set("server", v)
	}
	*server = v

	// Subdomain: flag, else the current folder name; empty means random.
	def = *sub
	if def == "" {
		def = folderSubdomain()
	}
	if v, err = ask("Subdomain", def); err != nil {
		return err
	}
	*sub = strings.ToLower(v)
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
