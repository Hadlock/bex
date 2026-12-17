# Bex

Bex is a per-user Rex-compatible terminal server for Bluetail and Linux. It serves the Rex protocol on a private Unix socket. OpenSSH can carry the connection over a LAN or WireGuard using the existing SSH account and keys.

## Build

On Linux, with Go 1.24 or later:

```sh
go build -o bex .
go test -race ./...
```

For Bluetail ARM64 or RV64, use the patched Go toolchain built by [system-a](../system-a/userland/go-bluetail). Point `BLUETAIL_GO_ROOT` at its toolchain directory and `BLUETAIL_GO_SEAL` at the matching `build/go-bluetail/seal` executable.

```sh
GOROOT="$BLUETAIL_GO_ROOT" GOTOOLCHAIN=local GOOS=systema GOARCH=arm64 CGO_ENABLED=0 \
  "$BLUETAIL_GO_ROOT/bin/go" build -ldflags='-s -w -R 4096 -T 0x40001000' -o bex.linked .
"$BLUETAIL_GO_SEAL" bex.linked bex 128 process,tty
```

Set `GOARCH=riscv64` for a Bluetail RV64 build. The Bluetail Go SDK currently supports ARM64 and RV64.

Bex uses CHANIX's native `PTY_CREATE` on Bluetail and `/dev/ptmx` on Linux.

## Install on Bluetail

On a Bluetail ARM64 or RV64 system enrolled in the SLOP stable channel:

```sh
slop update
slop install bex
bex version
```

For SSH discovery on an account where Rex is absent, link `~/.local/bin/rex` to the installed `bex` executable. An explicit SSH socket URL can connect to a server already started with `bex server start`.

## Connect

Put the target build in the SSH user's `~/.local/bin/bex`. On an account without Rex, link `~/.local/bin/rex` to `bex` so the client can discover the server. Start it with `~/.local/bin/bex server start`. The socket defaults to `$HOME/.bex/server.sock`.

In the macOS Rex app, choose **Add Remote Host…** and enter `ssh://bluetail@HOST`. You can also specify the server socket explicitly, for example `ssh://bluetail@HOST/home/bluetail/.bex/server.sock`. Preview 23 uses OpenSSH stream-local forwarding for this route, so the SSH daemon must permit it. The client can also invoke `rex __internal dial-stdio` on the authenticated host. [Rex remote access documentation](https://www.superlogical.com/rex/docs/linux/remote-access).

A CLI smoke check:

```sh
rex -S ssh://bluetail@HOST new bex-smoke
printf 'uname -s\n' | rex -S ssh://bluetail@HOST send -s bex-smoke
rex -S ssh://bluetail@HOST capture -s bex-smoke
```

## Protocol and compatibility

- **Control** is JSON over WebSocket at `/api/control` with subprotocol `rex.control.v1`. Hello and welcome negotiate the API revision. Requests carry an ID and method. Responses carry the ID and sequence number. Events have a per-connection sequence.
- **Terminal data** is binary WebSocket traffic at `/api/data` using `rex.data.terminal.v1`. The control connection attaches to a session and calls `data.connect` for a one-time ticket. The stream begins with a 17-byte HELLO and a 32-byte WELCOME, then carries a snapshot, resize records tagged with the channel nonce, and PTY output. Input and resize requests go through the control connection.
- **Snapshot** uses the bundled `blank.snp`, an empty 80×24 Ghostty v1 record stream captured from an isolated Rex 0.1.0-preview.23 server with a silent child. It ends at Ghostty's FINISH record. Bex replays up to 1 MiB of raw output after it. This can lose screen state when history has been truncated or output spans a resize.
- **Tabs.** Bex supports up to 64 windows per session, with split shell panes in each window. Rex’s tab-bar + opens a window in the current session. Rename tabs and sessions from the app. A close that requests undo keeps the shell alive until the undo period expires. Session creation opens a separate workspace. Sessions live in memory while the daemon runs. Each live shell pane needs one host PTY. Bluetail images with CHANIX’s 16-pair system-wide limit will reach that limit sooner when other programs also hold PTYs. A control reconnect within 60 seconds restores the client and its attachments. New data streams replay buffered output. Exact stream resume, Ghostty screen reconstruction, moving and resizing split borders, and restoring sessions after daemon restart are future compatibility work. Capture exposes retained raw output, including escape sequences, and supports reading it in bounded chunks.

[Rex server API](https://www.superlogical.com/rex/docs/reference/api), [rex-client wire types](https://docs.rs/rex-client/latest/rex_client/), [Ghostty snapshot format](https://lib.ghostty.org/vt/guide-snapshots.html).
