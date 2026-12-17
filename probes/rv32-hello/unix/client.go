//go:build chanix_rv32_probe && chanix_unix_client

package main

func main() {
	fd := must(call(socket, family, stream, 0, 0))
	must(address(fd, connect))
	for index := range payload {
		payload[index] = byte(index)
	}
	checkedWrite(fd)
	must(call(shutdown, fd, 1, 0, 0))
	checkedRead(fd)
	must(call(closeSocket, fd, 0, 0, 0))
	println("UNIX_CLIENT_OK")
}
