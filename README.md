# gotunnel

A small self-hosted HTTP tunnel, similar in spirit to Expose or ngrok.

```
gotunnel -subdomain myapp 8000      # → https://myapp.example.com
```

## How it works

- The client opens one WebSocket to `wss://<domain>/_tunnel`, sending a bearer token and
  the subdomain it wants. The server checks both **before** upgrading, so errors come back
  as plain HTTP statuses (401 bad token, 409 name taken, 400 invalid/reserved name).
- Both ends then run [yamux](https://github.com/hashicorp/yamux) over that WebSocket.
- For each request to `<sub>.<domain>`, the server's `httputil.ReverseProxy` dials a new
  yamux stream. The client runs an `http.Server` on the session (a yamux session is a
  `net.Listener`) and reverse-proxies to the local app.
- Because both hops are real HTTP/1.1 proxies, streaming responses (SSE), large uploads
  and WebSocket upgrades all work.
- TLS is handled by the proxy in front of the server (Caddy with a wildcard certificate).

```
browser ─https─▶ Caddy ─http─▶ gotunnel-server ══ yamux over wss ══ gotunnel ─http─▶ localhost:8000
```

## Layout

| path | |
|---|---|
| `client/` | `gotunnel`, the CLI you run on your machine |
| `server/` | `gotunnel-server`, runs on a VPS behind Caddy; `server/deploy/` has a systemd unit |
| `proto/` | handshake constants and yamux config shared by both |

## Install

macOS or Linux (Intel or ARM):

```
curl -fsSL https://raw.githubusercontent.com/jd-php/gotunnel/main/install.sh | sh
```

The script downloads the latest release for your machine, checks it against the release's
checksums and installs `gotunnel` to `/usr/local/bin` (asking for sudo if needed). Set
`GOTUNNEL_INSTALL_DIR` to put it somewhere else. Then run `gotunnel` in a project folder; the
first run asks for your token.

You can also download an archive yourself from the
[releases page](https://github.com/jd-php/gotunnel/releases). On macOS, a binary downloaded with a
browser is blocked until you run `xattr -d com.apple.quarantine gotunnel`.

### Updating

```
gotunnel update          # sudo gotunnel update if it lives in /usr/local/bin and that isn't writable
```

It downloads the latest release for your OS and CPU, verifies the checksum and replaces itself.
Running the install script again does the same. When a tunnel starts, gotunnel prints a one-line
notice if a newer version exists (checked at most once a day; `update_check = false` in the config
turns it off). `gotunnel -version` shows what you have.

## Build

```
make            # bin/gotunnel and bin/gotunnel-server
make install    # gotunnel into ~/.local/bin (PREFIX=... to change)
make mac        # bin/darwin-{arm64,amd64}/gotunnel, the client for macOS
make linux      # bin/linux/gotunnel-server, static linux/amd64 for the VPS
```

Or without make: `go build -o bin/gotunnel ./client` and `go build -o bin/gotunnel-server ./server`.

## Server

```
gotunnel-server -domain example.com -addr 127.0.0.1:8081 -tokens /etc/gotunnel/tokens
```

- `/etc/gotunnel/tokens`: one `token name` per line; `#` starts a comment. The server reloads it
  within a couple of seconds of any change (or on `SIGHUP`), without dropping tunnels.
- Add a user with `sudo gotunnel-server -new-token joe`: it generates a random token, appends it to
  the file (creating it `root:gotunnel 0640` if needed) and prints it for you to hand out.
  Revoke a token by deleting its line.
- `-reserved`: subdomains clients can't claim (default `www,api,admin,mail,expose`).
- Point Caddy's `<domain>, *.<domain>` site at `-addr`. See `server/deploy/gotunnel-server.service`
  for a systemd unit.

## Client

The server defaults to `share-dev.co.uk`. The first time you run `gotunnel` it asks for the domain
(press Enter to keep the default) and a token, and saves them
to `~/.config/gotunnel/config` (also on macOS; `$XDG_CONFIG_HOME` is respected):

```
# gotunnel client config. Flags and GOTUNNEL_* environment variables override these.
server = example.com
token = 4f9c…
```

Optional keys: `update_check = false` (no update notice), `tld` (default `test`, for `<current dir>.<tld>` detection), `host_header`
(see `-host-header`) and `qr = false` to hide the QR code. Lines starting with `#` are comments.

Flags win over `GOTUNNEL_SERVER` / `GOTUNNEL_TOKEN` / `GOTUNNEL_TLD`, which win over the file.
Older `~/.config/gotunnel/token` and `server` files are merged into it automatically.

The easiest way is `gotunnel -i`. It asks
for each setting and shows the default in brackets; press Enter to accept it:

```
$ cd ~/sites/myapp && gotunnel -i

  Local site [https://myapp.test]:
  Domain     [example.com]:
  Subdomain  [myapp]:
```

The local site defaults to `<current dir>.test`, the subdomain to the folder name (clear it for a
random one), and the domain to the last one you used.

Once connected it prints a QR code of the public URL so you can open it on a phone
(`-no-qr` turns it off).

Non-interactive use:

```
gotunnel -save-token <token>                 # write/replace the token in the config
cd ~/sites/myapp && gotunnel -subdomain myapp   # this directory's local site (see below)
gotunnel -subdomain myapp myapp.test         # bare hosts default to https://
gotunnel -subdomain myapp http://myapp.test  # any URL the client machine can reach
gotunnel 8000                                # http://localhost:8000, random subdomain
```

With no target, the client shares `<current dir>.test` like `expose share`, independent of
whichever tool serves it (lerd, Herd, Valet, …). `tld` in the config (or `$GOTUNNEL_TLD`) changes the TLD; HTTPS is
used if the site answers on 443, otherwise HTTP. If your site's name differs from the
folder name, pass the host explicitly. The local app receives its own hostname (`Host: myapp.test`), and TLS
verification is skipped for local certificates.

| flag | default | |
|---|---|---|
| `-server` | `$GOTUNNEL_SERVER`, else `server` in the config, else `share-dev.co.uk` | server domain (`localhost:PORT` uses plain ws, for testing) |
| `-token` | `$GOTUNNEL_TOKEN`, else `token` in the config | |
| `-subdomain` | random | |
| `-no-qr` | off | don't print a QR code of the public URL |
| `-host-header` | local host | `public` keeps the public hostname; any other value is sent literally |

The local app always receives `X-Forwarded-Host` (the public hostname) and
`X-Forwarded-Proto: https`. With Laravel, trust proxies (`TrustProxies` / `trustProxies(at: '*')`)
so that generated URLs use the public HTTPS address.

## Releasing

Push a tag and GitHub Actions vets and tests the code, builds the client (macOS and Linux, amd64
and arm64) and server (Linux) with the tag as their version, and publishes them with checksums as
a release:

```
git tag v0.2.0 && git push origin v0.2.0
```

Archive names carry no version (`gotunnel_darwin_arm64.tar.gz`), so
`/releases/latest/download/<name>` always serves the newest build; the install script and
`gotunnel update` rely on that.
