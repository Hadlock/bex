//go:build chanix_rv32_probe

package runtime

//export chanix_go_start
func chanixStart() {
	run()
	exit(0)
}

// The probe disables the scheduler and aborts if code tries to sleep.
func ticks() timeUnit                      { return 0 }
func ticksToNanoseconds(t timeUnit) int64  { return int64(t) }
func nanosecondsToTicks(ns int64) timeUnit { return timeUnit(ns) }
func sleepTicks(timeUnit)                  { abort() }
