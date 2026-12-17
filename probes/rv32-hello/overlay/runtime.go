//go:build chanix_rv32_probe

package runtime

//go:linkname chanixWrite chanix_write
func chanixWrite(c *byte) int32

//go:linkname chanixExit chanix_exit
func chanixExit(code int)

var stdoutByte byte

func putchar(c byte) {
	stdoutByte = c
	if chanixWrite(&stdoutByte) != 1 {
		exit(74)
	}
}
func getchar() byte { return 0 }
func buffered() int { return 0 }

func abort() { exit(1) }

func exit(code int) {
	chanixExit(code)
	for {
	}
}
