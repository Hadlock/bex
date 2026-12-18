//go:build !bex_rv32

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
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

const historyLimit = 1 << 20
const maxMessageBytes = 1 << 20
const terminalReadSize = 16 << 10

type hostTerminal struct {
	*os.File
	command *exec.Cmd
}

func launchTerminal(options launchOptions) (terminalEndpoint, error) {
	command := newCommand(options)
	master, err := startPTY(command)
	if err != nil {
		return nil, err
	}
	return &hostTerminal{File: master, command: command}, nil
}

func (p *hostTerminal) resize(size terminalSize) error { return resizePTY(p.File, size) }
func (p *hostTerminal) wait()                          { _ = p.command.Wait() }
func (p *hostTerminal) kill()                          { _ = p.command.Process.Kill() }

func newCommand(options launchOptions) *exec.Cmd {
	argv := options.Command
	if len(argv) == 0 {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		argv = []string{shell, "-i"}
	}
	command := exec.Command(argv[0], argv[1:]...)
	command.Dir = options.Cwd
	if command.Dir == "" {
		command.Dir, _ = os.UserHomeDir()
	}
	command.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	for name, value := range options.Env {
		if name != "" && !strings.Contains(name, "=") {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	return command
}
