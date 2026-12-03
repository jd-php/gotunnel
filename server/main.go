// gotunnel-server accepts tunnel clients and routes <sub>.<domain> traffic to them.
// It is meant to sit behind a TLS-terminating proxy (Caddy) that forwards both
// the apex and the wildcard to -addr.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/jd-php/gotunnel/proto"
)

var subdomainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type tunnel struct {
	sub     string
	user    string
	session *yamux.Session
	proxy   *httputil.ReverseProxy
}

type server struct {
	domain   string
	reserved map[string]bool

	mu      sync.RWMutex
	tokens  map[string]string // token -> user name
	tunnels map[string]*tunnel
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8081", "listen address (behind TLS proxy)")
	domain := flag.String("domain", "", "base domain, e.g. example.com (required)")
	tokensPath := flag.String("tokens", "/etc/gotunnel/tokens", `token file: one "token name" per line; reloaded when it changes or on SIGHUP`)
	reserved := flag.String("reserved", "www,api,admin,mail,expose", "comma-separated subdomains clients may not claim")
	newToken := flag.String("new-token", "", "generate a token for `name`, add it to the token file, print it and exit")
	flag.Parse()
	if *newToken != "" {
		tok, err := addToken(*tokensPath, *newToken)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Fprintf(os.Stderr, "added token for %s to %s (a running server picks it up within a few seconds)\n", *newToken, *tokensPath)
		fmt.Println(tok)
		return
	}
	if *domain == "" {
		log.Fatal("-domain is required")
	}

	s := &server{
		domain:   strings.ToLower(*domain),
		reserved: map[string]bool{},
		tunnels:  map[string]*tunnel{},
	}
	for _, r := range strings.Split(*reserved, ",") {
		if r = strings.TrimSpace(r); r != "" {
			s.reserved[r] = true
		}
	}
	if err := s.loadTokens(*tokensPath); err != nil {
		log.Fatalf("tokens: %v", err)
	}

	go s.watchTokens(*tokensPath)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           s,
		ReadHeaderTimeout: 15 * time.Second,
	}
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	}()
	log.Printf("gotunnel-server listening on %s for *.%s", *addr, s.domain)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (s *server) loadTokens(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tokens := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		name := "user"
		if len(fields) > 1 {
			name = fields[1]
		}
		tokens[fields[0]] = name
	}
	if err := sc.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.tokens = tokens
	s.mu.Unlock()
	log.Printf("loaded %d token(s)", len(tokens))
	return nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}

	if host == s.domain {
		if r.URL.Path == proto.ControlPath {
			s.handleControl(w, r)
			return
		}
		fmt.Fprintf(w, "gotunnel server for *.%s\n", s.domain)
		return
	}

	sub, ok := strings.CutSuffix(host, "."+s.domain)
	if !ok || strings.Contains(sub, ".") {
		http.Error(w, "unknown host", http.StatusNotFound)
		return
	}
	s.mu.RLock()
	t := s.tunnels[sub]
	s.mu.RUnlock()
	if t == nil {
		http.Error(w, fmt.Sprintf("no tunnel is connected for %s", host), http.StatusNotFound)
		return
	}
	t.proxy.ServeHTTP(w, r)
}

func (s *server) handleControl(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.RLock()
	user, ok := s.tokens[token]
	s.mu.RUnlock()
	if token == "" || !ok {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	sub := strings.ToLower(strings.TrimSpace(r.Header.Get(proto.HeaderSubdomain)))
	if sub != "" && (!subdomainRe.MatchString(sub) || s.reserved[sub]) {
		http.Error(w, fmt.Sprintf("subdomain %q is not allowed", sub), http.StatusBadRequest)
		return
	}

	// Claim the name before upgrading so a clash returns a plain 409.
	t := &tunnel{user: user}
	s.mu.Lock()
	if sub == "" {
		for sub == "" || s.tunnels[sub] != nil || s.reserved[sub] {
			sub = randomName()
		}
	} else if s.tunnels[sub] != nil {
		s.mu.Unlock()
		http.Error(w, fmt.Sprintf("subdomain %q is already in use", sub), http.StatusConflict)
		return
	}
	t.sub = sub
	s.tunnels[sub] = t
	s.mu.Unlock()
	release := func() {
		s.mu.Lock()
		if s.tunnels[sub] == t {
			delete(s.tunnels, sub)
		}
		s.mu.Unlock()
	}

	publicURL := "https://" + sub + "." + s.domain
	w.Header().Set(proto.HeaderPublicURL, publicURL)
	w.Header().Set(proto.HeaderVersion, proto.Version)
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		release()
		log.Printf("upgrade failed for %s: %v", sub, err)
		return
	}
	sess, err := yamux.Client(proto.WSConn(ws), proto.YamuxConfig())
	if err != nil {
		release()
		ws.Close(websocket.StatusInternalError, "yamux")
		return
	}
	t.session = sess
	t.proxy = newProxy(sess)

	log.Printf("+ %s connected as %s (%s)", user, publicURL, clientIP(r))
	<-sess.CloseChan()
	release()
	log.Printf("- %s disconnected (%s)", publicURL, user)
}

// newProxy forwards requests to the tunnel client over fresh yamux streams.
// The client side runs an HTTP server on those streams, so plain HTTP/1.1
// (including Upgrade for WebSockets) works end to end.
func newProxy(sess *yamux.Session) *httputil.ReverseProxy {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return sess.Open()
		},
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	}
	go func() {
		<-sess.CloseChan()
		transport.CloseIdleConnections()
	}()
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // stream responses (SSE, chunked) immediately
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "tunnel"
			pr.Out.Host = pr.In.Host
			// We trust the fronting proxy (Caddy); pass its forwarding headers on.
			for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host"} {
				if v := pr.In.Header.Get(h); v != "" {
					pr.Out.Header.Set(h, v)
				}
			}
			if pr.Out.Header.Get("X-Forwarded-Host") == "" {
				pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			}
			if pr.Out.Header.Get("X-Forwarded-Proto") == "" {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "tunnel error: "+err.Error(), http.StatusBadGateway)
		},
	}
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	return r.RemoteAddr
}

func randomName() string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 8)
	rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
