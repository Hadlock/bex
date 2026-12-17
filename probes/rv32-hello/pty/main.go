//go:build chanix_rv32_probe

package main

import "unsafe"

//go:linkname call chanix_unix_call
func call(number uint32, a0, a1, a2, a3 uintptr) int32

const (
	closeFD    = 0x051
	read       = 0x053
	write      = 0x054
	poll       = 0x0a8
	ptyCreate  = 0x0c0
	ttyControl = 0x0c1
	getSize    = 5
	setSize    = 6
	nonblock   = 0x800
)

var fds [2]uint32
var size [4]uint16
var buffer [16]byte

func must(got, want int32) {
	if got != want {
		println("got", got, "want", want)
		panic("PTY syscall mismatch")
	}
}

func writeText(fd uintptr, text string) {
	copy(buffer[:], text)
	must(call(write, fd, uintptr(unsafe.Pointer(&buffer)), uintptr(len(text)), 0), int32(len(text)))
}

func readText(fd uintptr, text string) {
	n := call(read, fd, uintptr(unsafe.Pointer(&buffer)), uintptr(len(buffer)), 0)
	must(n, int32(len(text)))
	if string(buffer[:n]) != text {
		panic("PTY bytes differ")
	}
}

func main() {
	must(call(ptyCreate, 0, 0, 0, 0), -14)
	must(call(ptyCreate, uintptr(unsafe.Pointer(&fds)), nonblock, 0, 0), 0)
	master, slave := uintptr(fds[0]), uintptr(fds[1])
	if master == slave {
		panic("aliased PTY descriptors")
	}
	must(call(read, master, uintptr(unsafe.Pointer(&buffer)), 1, 0), -11)
	must(call(ttyControl, master, getSize, uintptr(unsafe.Pointer(&size)), 8), 0)
	if size[0] != 24 || size[1] != 80 {
		panic("bad default size")
	}
	size[0], size[1] = 34, 101
	must(call(ttyControl, master, setSize, uintptr(unsafe.Pointer(&size)), 8), 0)
	size[0], size[1] = 0, 0
	must(call(ttyControl, slave, getSize, uintptr(unsafe.Pointer(&size)), 8), 0)
	if size[0] != 34 || size[1] != 101 {
		panic("window size was not shared")
	}
	writeText(master, "hello\r")
	readText(slave, "hello\n")
	readText(master, "hello\r\n")
	writeText(slave, "reply\n")
	must(call(closeFD, slave, 0, 0, 0), 0)
	readText(master, "reply\r\n")
	must(call(read, master, uintptr(unsafe.Pointer(&buffer)), 1, 0), 0)
	must(call(closeFD, master, 0, 0, 0), 0)
	println("RV32_PTY_OK")
}
