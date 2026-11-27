.PHONY: all client server linux clean

all: client server

client:
	go build -o bin/gotunnel ./client

server:
	go build -o bin/gotunnel-server ./server

# Static linux/amd64 server binary for a VPS.
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/linux/gotunnel-server ./server

clean:
	rm -rf bin
