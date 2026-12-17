package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

func ioctl(fd uintptr, operation uintptr, value unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, operation, uintptr(value))
	if errno != 0 {
		return errno
	}
	return nil
}

type terminalSize struct {
	Rows, Columns, Width, Height uint16
}

func resizePTY(master *os.File, size terminalSize) error {
	return ioctl(master.Fd(), syscall.TIOCSWINSZ, unsafe.Pointer(&size))
}

func startPTY(command *exec.Cmd) (*os.File, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, fmt.Errorf("open PTY: %w", err)
	}
	defer slave.Close()
	if err = resizePTY(master, terminalSize{Rows: 24, Columns: 80, Width: 640, Height: 384}); err == nil {
		command.Stdin, command.Stdout, command.Stderr = slave, slave, slave
		command.SysProcAttr = ptyProcessAttr()
		if err = command.Start(); err != nil {
			err = fmt.Errorf("start shell: %w", err)
		}
	} else {
		err = fmt.Errorf("set PTY size: %w", err)
	}
	if err != nil {
		master.Close()
		return nil, err
	}
	return master, nil
}
