//go:build chanix_rv32_probe

package main

import _ "unsafe"

//go:linkname readBytes chanix_read_bytes
func readBytes(fd uintptr, p *byte, n uintptr) int32

//go:linkname writeBytes chanix_write_bytes
func writeBytes(fd uintptr, p *byte, n uintptr) int32

//go:linkname exit chanix_exit
func exit(status int)

var buffer [4096]byte
var diagnostic = [...]byte{0xff, '\n', 0x00, '\r', 0x80}

func main() {
	for {
		count := readBytes(0, &buffer[0], uintptr(len(buffer)))
		if count == 0 {
			if writeBytes(2, &diagnostic[0], uintptr(len(diagnostic))) != int32(len(diagnostic)) {
				exit(60)
			}
			exit(23)
			return
		}
		if count < 0 {
			exit(61)
			return
		}
		for offset := int32(0); offset < count; {
			written := writeBytes(1, &buffer[offset], uintptr(count-offset))
			if written <= 0 {
				exit(62)
				return
			}
			offset += written
		}
	}
}
