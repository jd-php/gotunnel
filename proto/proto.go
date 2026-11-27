// Package proto holds the constants shared by the gotunnel client and server.
//
// Handshake: the client makes a WebSocket request to https://<domain>/_tunnel
// carrying its token and the subdomain it wants. The server checks both before
// upgrading, so failures come back as ordinary HTTP errors with a text body.
// On success the 101 response carries the public URL, and both sides run yamux
// over the WebSocket: the server opens one stream per proxied connection and
// the client serves HTTP on those streams.
package proto

import (
	"context"
	"net"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

const (
	ControlPath     = "/_tunnel"
	HeaderSubdomain = "X-Tunnel-Subdomain"
	HeaderPublicURL = "X-Tunnel-Public-URL"
	HeaderVersion   = "X-Tunnel-Version"
	Version         = "1"
)

// YamuxConfig is shared so both ends agree on keepalives and window sizes.
func YamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.KeepAliveInterval = 20 * time.Second
	c.ConnectionWriteTimeout = 30 * time.Second
	c.MaxStreamWindowSize = 1 << 20 // 1 MiB per stream for decent throughput
	c.LogOutput = nil
	c.Logger = discardLogger{}
	return c
}

type discardLogger struct{}

func (discardLogger) Print(...any)          {}
func (discardLogger) Printf(string, ...any) {}
func (discardLogger) Println(...any)        {}

// WSConn turns a WebSocket into a byte-stream net.Conn suitable for yamux.
// Its lifetime ends when the WebSocket closes.
func WSConn(c *websocket.Conn) net.Conn {
	c.SetReadLimit(-1)
	return websocket.NetConn(context.Background(), c, websocket.MessageBinary)
}
