//go:build chanix_rv32_probe

package runtime

//export chanix_go_start
func chanixStart() {
	run()
	exit(0)
}

//go:linkname chanixWrite chanix_write
func chanixWrite(c *byte) int32

//go:linkname chanixExit chanix_exit
func chanixExit(code int)

// The probe disables the scheduler and aborts if code tries to sleep.

func ticks() timeUnit                      { return 0 }
func ticksToNanoseconds(t timeUnit) int64  { return int64(t) }
func nanosecondsToTicks(ns int64) timeUnit { return timeUnit(ns) }
func sleepTicks(timeUnit)                  { abort() }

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
