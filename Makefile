.PHONY: all client server linux mac install clean

PREFIX ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

all: client server

client:
	go build -ldflags "$(LDFLAGS)" -o bin/gotunnel ./client

server:
	go build -o bin/gotunnel-server ./server

# Static linux/amd64 server binary for a VPS.
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/linux/gotunnel-server ./server

# macOS client binaries (Apple Silicon and Intel).
mac:
	GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/darwin-arm64/gotunnel ./client
	GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/darwin-amd64/gotunnel ./client

# Installs gotunnel into $(PREFIX)/bin.
install: client
	install -Dm755 bin/gotunnel $(PREFIX)/bin/gotunnel

clean:
	rm -rf bin
