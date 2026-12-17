//go:build chanix_rv32_probe && chanix_unix_server

package main

import (
	"time"
	"unsafe"
)

func main() {
	probe := must(call(socket, family, stream|nonblock, 0, 0))
	name[len(name)-1] = 'x'
	must(address(probe, bind))
	must(call(listen, probe, 1, 0, 0))
	if call(accept, probe, 0, 0, 0) != -11 {
		panic("nonblocking accept did not return EAGAIN")
	}
	start := time.Now()
	if ready, events := waitReady(probe, 15); ready != 0 || events != 0 || time.Since(start) < 15*time.Millisecond {
		panic("poll returned before the deadline")
	}
	must(call(closeSocket, probe, 0, 0, 0))
	if ready, events := waitReady(probe, 0); ready != 1 || events != pollInvalid {
		panic("poll did not flag a closed descriptor")
	}
	name[len(name)-1] = '2'

	fd := must(call(socket, family, stream, 0, 0))
	must(address(fd, bind))
	duplicate := must(call(socket, family, stream|nonblock, 0, 0))
	if address(duplicate, bind) != -98 {
		panic("address was not reserved")
	}
	if address(duplicate, connect) != -111 {
		panic("bind incorrectly enabled connect")
	}
	must(call(closeSocket, duplicate, 0, 0, 0))
	must(call(listen, fd, 1, 0, 0))
	println("UNIX_LISTEN_READY")
	var peer = [4]byte{0, 0, 0xaa, 0xbb}
	var length uint32 = 4
	connection := must(call(accept, fd, uintptr(unsafe.Pointer(&peer[0])), uintptr(unsafe.Pointer(&length)), 0))
	if length != 2 || peer != [4]byte{1, 0, 0xaa, 0xbb} {
		panic("wrong peer address")
	}
	must(call(closeSocket, fd, 0, 0, 0))
	if ready, events := waitReady(connection, 500); ready != 1 || events&(pollInput|pollHangup) == 0 {
		panic("poll missed incoming data")
	}
	checkedRead(connection)
	checkedWrite(connection)
	must(call(shutdown, connection, 1, 0, 0))
	must(call(closeSocket, connection, 0, 0, 0))
	println("UNIX_SERVER_OK")
}
