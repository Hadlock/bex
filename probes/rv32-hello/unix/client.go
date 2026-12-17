//go:build chanix_rv32_probe && chanix_unix_client

package main

import "time"

func main() {
	fd := must(call(socket, family, stream, 0, 0))
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		status := address(fd, connect)
		if status != -111 || !time.Now().Before(deadline) {
			must(status)
			break
		}
		time.Sleep(time.Millisecond)
	}
	for index := range payload {
		payload[index] = byte(index)
	}
	checkedWrite(fd)
	must(call(shutdown, fd, 1, 0, 0))
	checkedRead(fd)
	must(call(closeSocket, fd, 0, 0, 0))
	println("UNIX_CLIENT_OK")
}
