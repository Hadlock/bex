//go:build chanix_rv32_probe

package interrupt

// The probe runs a single userspace thread. Interrupts are owned by CHANIX.
type State uintptr

func Disable() State { return 0 }
func Restore(State)  {}
func In() bool       { return false }
