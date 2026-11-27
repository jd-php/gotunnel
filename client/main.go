// gotunnel shares a local HTTP service through a gotunnel-server.
//
//	gotunnel 8000
//	gotunnel -subdomain myapp http://localhost:8000
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/jd-php/gotunnel/proto"
)

var (
	showQR = true
	lastQR string
)

// errFatal marks errors that reconnecting won't fix (bad token, name taken).
type errFatal struct{ error }

func main() {
	server := flag.String("server", os.Getenv("GOTUNNEL_SERVER"), "tunnel server domain, e.g. example.com (default: $GOTUNNEL_SERVER, else the last one used)")
	token := flag.String("token", "", "auth token (default: $GOTUNNEL_TOKEN or ~/.config/gotunnel/token)")
	sub := flag.String("subdomain", "", "subdomain to claim (default: random)")
	hostHeader := flag.String("host-header", "", `Host header sent to the local app: "" keeps the local host (e.g. localhost:8000), "public" keeps the public hostname, anything else is used literally`)
	noQR := flag.Bool("no-qr", false, "don't print a QR code of the public URL")
	interact := flag.Bool("i", false, "ask for the local site, domain and subdomain (the default when run as \"share\")")
	saveToken := flag.String("save-token", "", "save a token to ~/.config/gotunnel/token and exit")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: gotunnel [flags] [port | host | url]\n\n  share                                  (interactive: asks for site, domain, subdomain)\n  gotunnel -subdomain myapp              (https://<current dir>.test)\n  gotunnel -subdomain myapp myapp.test   (same as https://myapp.test)\n  gotunnel 8000                          (http://localhost:8000)\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	showQR = !*noQR

	if *saveToken != "" {
		if err := writeToken(*saveToken); err != nil {
			log.Fatal(err)
		}
		fmt.Println("token saved to", tokenPath())
		return
	}
	var target *url.URL
	var err error
	if flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	if flag.NArg() == 1 {
		if target, err = parseTarget(flag.Arg(0)); err != nil {
			log.Fatal(err)
		}
	}
	if *interact || filepath.Base(os.Args[0]) == "share" {
		if err := interactive(server, sub, token, &target); err != nil {
			log.Fatal(err)
		}
	}
	if target == nil {
		if target, err = detectSite(); err != nil {
			log.Fatal(err)
		}
	}
	if *server == "" {
		*server = loadConfig("server")
	}
	if *server == "" {
		log.Fatal("no server: pass -server, set GOTUNNEL_SERVER, or run share once")
	}
	if *token == "" {
		*token = loadToken()
	}
	if *token == "" {
		log.Fatal("no token: pass -token, set GOTUNNEL_TOKEN, or run gotunnel -save-token <token>")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	handler := newLocalProxy(target, *hostHeader)
	backoff := time.Second
	for {
		start := time.Now()
		err := run(ctx, *server, *token, *sub, target, handler)
		if ctx.Err() != nil {
			fmt.Println("\nbye")
			return
		}
		var fatal errFatal
		if errors.As(err, &fatal) {
			log.Fatal(fatal.error)
		}
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		log.Printf("disconnected: %v (reconnecting in %s)", err, backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func run(ctx context.Context, server, token, sub string, target *url.URL, handler http.Handler) error {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	h.Set(proto.HeaderVersion, proto.Version)
	if sub != "" {
		h.Set(proto.HeaderSubdomain, sub)
	}
	scheme := "wss"
	if strings.HasPrefix(server, "localhost") || strings.HasPrefix(server, "127.") {
		scheme = "ws" // local testing without TLS
	}

	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, resp, err := websocket.Dial(dialCtx, scheme+"://"+server+proto.ControlPath, &websocket.DialOptions{HTTPHeader: h})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode >= 400 && resp.StatusCode < 500 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			return errFatal{fmt.Errorf("server refused tunnel (%s): %s", resp.Status, strings.TrimSpace(string(body)))}
		}
		return err
	}
	publicURL := resp.Header.Get(proto.HeaderPublicURL)

	sess, err := yamux.Server(proto.WSConn(ws), proto.YamuxConfig())
	if err != nil {
		ws.Close(websocket.StatusInternalError, "yamux")
		return err
	}
	defer sess.Close()

	fmt.Printf("\n  Forwarding  %s  →  %s\n\n", publicURL, target)
	// Show the QR code on first connect, and again only if the URL changes.
	if showQR && publicURL != "" && publicURL != lastQR {
		printQR(os.Stdout, publicURL)
		fmt.Println()
		lastQR = publicURL
	}

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
	go func() {
		select {
		case <-ctx.Done():
		case <-sess.CloseChan():
		}
		srv.Close()
		sess.Close()
	}()
	// yamux.Session is a net.Listener: every stream the server opens is a connection.
	err = srv.Serve(sess)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, io.EOF) {
		err = errors.New("connection closed")
	}
	return err
}

// newLocalProxy forwards tunnelled requests to the local app and logs them.
func newLocalProxy(target *url.URL, hostHeader string) http.Handler {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Local dev sites often use a self-signed or local-CA certificate.
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			publicHost := pr.In.Host
			pr.SetURL(target) // also sets Out.Host to the target host
			switch hostHeader {
			case "":
			case "public":
				pr.Out.Host = publicHost
			default:
				pr.Out.Host = hostHeader
			}
			// Keep the forwarding headers the server already set.
			for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host"} {
				if v := pr.In.Header.Get(k); v != "" {
					pr.Out.Header.Set(k, v)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "gotunnel: local app unreachable at "+target.String()+": "+err.Error(), http.StatusBadGateway)
		},
	}
	var n atomic.Int64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		rp.ServeHTTP(rec, r)
		fmt.Printf("  %4d  %3d  %-6s %s  %s\n", n.Add(1), rec.status, r.Method, r.URL.RequestURI(), time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int)        { s.status = code; s.ResponseWriter.WriteHeader(code) }
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Flush and Hijack must pass through for streaming and WebSocket upgrades.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	// ReverseProxy hijacks only to complete a protocol upgrade.
	s.status = http.StatusSwitchingProtocols
	return http.NewResponseController(s.ResponseWriter).Hijack()
}

// parseTarget accepts a port ("8000"), a URL ("https://site.test"), or a bare
// host ("site.test", "localhost:8000"). Bare local-dev hostnames default to
// https, since lerd/Valet/Herd sites serve TLS; localhost and IPs default to http.
func parseTarget(arg string) (*url.URL, error) {
	if !strings.Contains(arg, "://") {
		host := arg
		if h, _, err := net.SplitHostPort(arg); err == nil {
			host = h
		}
		switch {
		case isAllDigits(arg):
			arg = "http://localhost:" + arg
		case host == "localhost" || net.ParseIP(host) != nil:
			arg = "http://" + arg
		default:
			arg = "https://" + arg
		}
	}
	u, err := url.Parse(arg)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad target %q", arg)
	}
	return u, nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func tokenPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "gotunnel", "token")
}

func loadToken() string {
	if v := os.Getenv("GOTUNNEL_TOKEN"); v != "" {
		return v
	}
	b, _ := os.ReadFile(tokenPath())
	return strings.TrimSpace(string(b))
}

func writeToken(t string) error {
	p := tokenPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(strings.TrimSpace(t)+"\n"), 0o600)
}
