//go:build chanix_rv32_probe

package main

import (
	"runtime"
	"time"
)

func main() {
	println("RV32 probe started")
	ch := make(chan []byte)
	go func() {
		buf := make([]byte, 2048)
		buf[0], buf[len(buf)-1] = 23, 42
		time.Sleep(25 * time.Millisecond)
		ch <- buf
	}()
	start := time.Now()
	buf := <-ch
	runtime.GC()
	if buf[0] != 23 || buf[len(buf)-1] != 42 || time.Since(start) < 25*time.Millisecond {
		panic("RV32 scheduler or GC check failed")
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	println("RV32 runtime OK heap=", stats.HeapAlloc, "heap_sys=", stats.HeapSys, "elapsed_ms=", time.Since(start).Milliseconds())
}
