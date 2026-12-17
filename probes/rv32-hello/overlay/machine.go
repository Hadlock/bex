//go:build chanix_rv32_probe

package machine

const deviceName = "CHANIX RV32"

func (Pin) Set(bool) { panic("GPIO is unavailable in the CHANIX userspace probe") }
