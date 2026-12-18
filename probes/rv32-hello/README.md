# Go hello world on CHANIX RV32

This probe builds a static RV32IMAFC / ILP32F ELF32 for the ESP32-S31
userspace ABI. The CHANIX loader supplies the stack and zeroes BSS. The overlay
starts the TinyGo application, routes its console output through CHANIX
`WRITE`, and passes its exit status through CHANIX `EXIT`. It uses the
minimal CHANIX ABI 2.0 profile and requests no optional capabilities.

## Build

Use TinyGo 0.45.0 with Go 1.27.2 on `PATH`. Set `TINYGO` to the path to
the TinyGo executable if it is outside `PATH`.

```sh
./probes/rv32-hello/build.sh /tmp/go-hello.elf
readelf -hln /tmp/go-hello.elf
```

The build applies the runtime and target overlays in a temporary directory.
The target uses TinyGo's existing RV32 compiler backend. Its `goarch` field
follows TinyGo's 32-bit RISC-V configuration, which uses `arm` for Go
standard-library file selection. The LLVM target and resulting ELF are RV32.

## QEMU checkpoint

Verified with QEMU 10.0.13 and the ESP32-S31 `qemu-virt` configuration at
system-a revision `4dac15979e`. Use the private `run-esp32s31-qemu` boot
configuration from that revision. In the test kernel's `FLASH_PACKAGES`,
add a QEMU-only command entry named `go-hello`. Set `elf_flash_addr` to
`0x00400000` and `elf_bytes` to the exact ELF file size. Add a QEMU loader
device for the ELF's raw bytes at `0x80630000`. This is the
`0x80280000` bundle base plus the offset from the guest's flash address
`0x00050000`.

At the guest shell, run `go-hello &` and check for both lines:

```text
hello from Go on CHANIX RV32
[done] pid=13 (go-hello) exit=0
```

The PID varies. The hello-world profile uses `gc=none` and `scheduler=none`.

## Heap, goroutines, and timer

```sh
./probes/rv32-hello/build.sh /tmp/go-runtime.elf runtime
```

This profile reserves a 128 KiB heap, enables TinyGo's conservative collector,
and runs cooperative goroutines on one CHANIX thread. The scheduler uses
CHANIX `CLOCK_GETTIME` and `NANOSLEEP`. Its task switch stays in user mode.

For the QEMU fixture, add a second command named `go-runtime`, with
`elf_flash_addr` set to `0x00410000` and `elf_bytes` set to the ELF's byte
count. Load the raw ELF at `0x80640000`. Run `go-runtime &` at the guest shell.
It checks a heap buffer delivered over a channel after a 25 ms sleep and
verifies that it survives an explicit garbage collection.

The QEMU run reported approximately 6 KiB of live heap and exited with status
zero. The test covers integer workloads and single-threaded cooperative
scheduling. Physical hardware, I/O polling, and Bex remain separate checkpoints.

## Binary SSH exec

```sh
./probes/rv32-hello/build.sh /tmp/go-ssh-echo.elf ssh
```

On a private ESP32-S31 QEMU fixture, register the probe as `go-ssh-echo` at
`elf_flash_addr=0x00420000`, with the actual ELF size, and load its raw bytes
at `0x80650000`. Invoke it through authenticated SSH without allocating a PTY.
It echoes stdin to stdout byte for byte through EOF, writes five known bytes
to stderr, and exits with status 23. Check empty input and input larger than
the SSH channel window. For disconnect coverage, send bytes with stdin still
open, verify their echo, close the SSH connection, and start a new exec
connection.

## Local Unix streams between processes

```sh
./probes/rv32-hello/build.sh /tmp/go-unix-server.elf unix-server
./probes/rv32-hello/build.sh /tmp/go-unix-client.elf unix-client
```

Register the commands in the private QEMU fixture with their exact ELF sizes.
Use flash addresses `0x00430000` and `0x00438000`; the corresponding QEMU raw
loader addresses are `0x80660000` and `0x80668000`. Run `go-unix-server &`
and then `go-unix-client &`. Both jobs must exit zero after exchanging 16,385
bytes in each direction and checking EOF after a write half-close. The server
also checks nonblocking accept, duplicate bind, and rejection of connections
before listen. These probes use a Linux-style abstract `AF_UNIX` address.

## Server-only WebSocket framing

```sh
./probes/rv32-hello/build.sh /tmp/go-websocket.elf websocket
```

The private build directory uses the repository's locked Gorilla WebSocket
dependency and selects its server files. The probe exercises Gorilla's actual
HTTP upgrade, reads a masked binary frame, and writes the reply using an
in-memory connection. SSH supplies encryption for Bex's local transport.
The probe covers WebSocket framing and leaves the Bex listener and shell
integration open.

For a private QEMU fixture, register `go-websocket` at flash address
`0x00060000` and load the raw ELF at `0x80290000`. Run `go-websocket &`
and check for `RV32_WEBSOCKET_SERVER_OK` followed by exit status zero.

## PTY master and slave

```sh
./probes/rv32-hello/build.sh /tmp/go-pty.elf pty
```

Register `go-pty` in a private QEMU fixture at flash address `0x00400000`
and load its ELF at `0x80630000`. Run `go-pty &` and check for
`RV32_PTY_OK` and exit status zero. The probe checks a bounded PTY pair,
canonical input and echo, LF-to-CRLF translation, a window-size change
visible on both ends, and buffered output followed by EOF on slave close.

## Native Bex server and shell

Build the two RV32 ELF packages with TinyGo and its supported Go toolchain:

```sh
probes/rv32-hello/build.sh bex.elf bex
probes/rv32-hello/build.sh sh.elf sh
llvm-strip --strip-all bex.elf sh.elf
```

Use a CHANIX ESP32-S31 kernel with PTY process spawning, RAM package loading
and SSH stream-local forwarding. The UART shell accepts
`rex-key deploy <hex-ed25519-public-key>` for deployment and
`rex-key rex <hex-ed25519-public-key>` for the client. Both commands take
the 32 raw public-key bytes as 64 hex digits. Load each ELF over the
authenticated deploy connection with:

```sh
ssh -i "$deploy_identity" root@"$board" \
  "ram-package-load bex $(wc -c < bex.elf) $(sha256sum bex.elf | cut -d' ' -f1)" < bex.elf
ssh -i "$deploy_identity" root@"$board" \
  "ram-package-load sh $(wc -c < sh.elf) $(sha256sum sh.elf | cut -d' ' -f1)" < sh.elf
```

Run `bex server run &` from UART and use
`ssh://root@BOARD_IP/home/root/.bex/server.sock` in Rex. After deployment,
`rex-key deploy clear` removes the deploy credential. The Rex key can open
the Bex socket. The app, shell and authorized keys live in RAM until reboot.
The RV32 shell provides a small set of builtins and launches the board's
packaged ELF commands. This build supports three live terminal shells over
one SSH connection. A request beyond that limit returns a capacity error
until a shell exits or closes.
