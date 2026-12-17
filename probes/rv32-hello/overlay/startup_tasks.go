//go:build chanix_rv32_probe

package runtime

//export chanix_go_start
func chanixStart(initialSP uintptr) {
	stackTop = initialSP
	run()
	exit(0)
}

type chanixTimespec struct {
	sec  int64
	nsec int64
}

var clockValue, sleepValue chanixTimespec

//go:linkname chanixClock chanix_clock
func chanixClock(ts *chanixTimespec) int32

//go:linkname chanixSleep chanix_sleep
func chanixSleep(ts *chanixTimespec) int32

func ticks() timeUnit {
	if chanixClock(&clockValue) != 0 {
		exit(75)
	}
	return timeUnit(clockValue.sec*1_000_000_000 + clockValue.nsec)
}

func ticksToNanoseconds(t timeUnit) int64  { return int64(t) }
func nanosecondsToTicks(ns int64) timeUnit { return timeUnit(ns) }
func sleepTicks(d timeUnit) {
	if d <= 0 {
		return
	}
	ms := (int64(d)-1)/1_000_000 + 1
	sleepValue.sec, sleepValue.nsec = ms/1000, (ms%1000)*1_000_000
	if chanixSleep(&sleepValue) != 0 {
		exit(76)
	}
}
