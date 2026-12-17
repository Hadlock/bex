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

The PID varies. The probe uses `gc=none` and `scheduler=none`. Physical board
execution, allocation, goroutines, timers, and I/O polling are later
checkpoints.
