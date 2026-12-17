//go:build chanix_rv32_probe

package main

import "unsafe"

//go:linkname call chanix_unix_call
func call(number uint32, a0, a1, a2, a3 uintptr) int32

const (
	poll        = 0x0a8
	socket      = 0x0b0
	bind        = 0x0b2
	listen      = 0x0b3
	connect     = 0x0b4
	accept      = 0x0b5
	shutdown    = 0x0b8
	read        = 0x053
	write       = 0x054
	closeSocket = 0x051
	stream      = 1
	family      = 1
	nonblock    = 0x800
)

var name = [...]byte{1, 0, 0, 'b', 'e', 'x', '.', 'r', 'v', '3', '2'}
var payload [16385]byte
var one [1]byte

const (
	pollInput   = 1
	pollHangup  = 16
	pollInvalid = 32
)

type pollFD struct {
	fd       int32
	events   uint16
	observed uint16
}

var pollItem pollFD

func waitReady(fd uintptr, timeout uintptr) (uintptr, uint16) {
	pollItem = pollFD{fd: int32(fd), events: pollInput}
	ready := must(call(poll, uintptr(unsafe.Pointer(&pollItem)), 1, timeout, 0))
	return ready, pollItem.observed
}

func must(value int32) uintptr {
	if value < 0 {
		println("syscall status", value)
		panic("unexpected RV32 Unix socket error")
	}
	return uintptr(value)
}

func address(fd uintptr, syscall uint32) int32 {
	return call(syscall, fd, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)), 0)
}

func checkedWrite(fd uintptr) {
	for offset := 0; offset < len(payload); {
		n := must(call(write, fd, uintptr(unsafe.Pointer(&payload[offset])), uintptr(len(payload)-offset), 0))
		if n == 0 {
			panic("missing bytes while writing")
		}
		offset += int(n)
	}
}

func checkedRead(fd uintptr) {
	for offset := 0; offset < len(payload); {
		n := must(call(read, fd, uintptr(unsafe.Pointer(&payload[offset])), uintptr(len(payload)-offset), 0))
		if n == 0 {
			panic("unexpected EOF")
		}
		offset += int(n)
	}
	if call(read, fd, uintptr(unsafe.Pointer(&one[0])), 1, 0) != 0 {
		panic("missing EOF")
	}
	for index, value := range payload {
		if value != byte(index) {
			panic("incorrect payload")
		}
	}
}
