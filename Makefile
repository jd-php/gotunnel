.PHONY: all client server linux install clean

PREFIX ?= $(HOME)/.local

all: client server

client:
	go build -o bin/gotunnel ./client

server:
	go build -o bin/gotunnel-server ./server

# Static linux/amd64 server binary for a VPS.
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/linux/gotunnel-server ./server

# Installs gotunnel into $(PREFIX)/bin.
install: client
	install -Dm755 bin/gotunnel $(PREFIX)/bin/gotunnel

clean:
	rm -rf bin
