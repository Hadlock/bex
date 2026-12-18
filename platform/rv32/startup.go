//go:build ignore

package runtime

import "unsafe"

//export chanix_go_start
func chanixStart(initialSP uintptr) {
	chanixInitialSP = initialSP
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

var chanixInitialSP uintptr

//go:linkname chanixArgs main.chanixArgs
func chanixArgs() []string {
	base := chanixInitialSP
	count := int(*(*uint32)(unsafe.Pointer(base)))
	if count < 1 || count > 16 {
		return nil
	}
	arguments := make([]string, count)
	for i := range arguments {
		address := uintptr(*(*uint32)(unsafe.Pointer(base + uintptr(i+1)*4)))
		for length := 0; length <= 512; length++ {
			if *(*byte)(unsafe.Pointer(address + uintptr(length))) == 0 {
				arguments[i] = string(unsafe.Slice((*byte)(unsafe.Pointer(address)), length))
				break
			}
		}
	}
	return arguments
}
