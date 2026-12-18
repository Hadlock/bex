//go:build systema && (arm64 || riscv64) && !bex_rv32

package main

import (
	"os"
	"syscall"
)

//go:noescape
func chanixPTYCreate(pair *[2]uint32) int64

func openPTY() (*os.File, *os.File, error) {
	var pair [2]uint32
	if result := chanixPTYCreate(&pair); result < 0 {
		return nil, nil, syscall.Errno(-result)
	}
	return os.NewFile(uintptr(pair[0]), "pty-master"), os.NewFile(uintptr(pair[1]), "pty-slave"), nil
}

func ptyProcessAttr() *syscall.SysProcAttr {
	// CHANIX SPAWN_NEW_SESSION acquires its controlling PTY through child fd 0.
	return &syscall.SysProcAttr{Setsid: true}
}
