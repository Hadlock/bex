//go:build bex_rv32 && tinygo

package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	rvClose    = 0x051
	rvRead     = 0x053
	rvWrite    = 0x054
	rvPoll     = 0x0a8
	rvEntropy  = 0x03d
	rvSocket   = 0x0b0
	rvBind     = 0x0b2
	rvListen   = 0x0b3
	rvConnect  = 0x0b4
	rvAccept   = 0x0b5
	rvShutdown = 0x0b8
	rvPty      = 0x0c0
	rvTTY      = 0x0c1
	rvSpawn    = 0x006
	rvWait     = 0x007
	rvKill     = 0x030
	rvAgain    = -11
	rvFlags    = 0x80800
)

//go:linkname chanixCall bex_chanix_call
func chanixCall(number uint32, a0, a1, a2, a3, a4, a5 uintptr) int32

func rvCall(number uint32, a0, a1, a2 uintptr) int32 {
	return chanixCall(number, a0, a1, a2, 0, 0, 0)
}

type rvError int32

func (e rvError) Error() string { return fmt.Sprintf("CHANIX errno %d", -e) }

func rvErr(result int32) error {
	if result < 0 {
		return rvError(result)
	}
	return nil
}

type rvTimeout struct{}

func (rvTimeout) Error() string   { return "I/O deadline exceeded" }
func (rvTimeout) Timeout() bool   { return true }
func (rvTimeout) Temporary() bool { return true }

type rvAddress string

func (a rvAddress) Network() string { return "unix" }
func (a rvAddress) String() string  { return string(a) }

const rvEndpoint = rvAddress("@bex")

type rvConn struct {
	mu         sync.Mutex
	fd         uintptr
	closed     bool
	readUntil  time.Time
	writeUntil time.Time
	blocking   bool
}

func rvReady(fd uintptr, number uint32) bool {
	record := struct {
		fd               int32
		events, observed uint16
	}{fd: int32(fd), events: 1}
	if number == rvWrite {
		record.events = 4
	}
	return rvCall(rvPoll, uintptr(unsafe.Pointer(&record)), 1, 0) == 1
}

func (c *rvConn) readOrWrite(number uint32, buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return 0, net.ErrClosed
		}
		deadline := c.readUntil
		if number == rvWrite {
			deadline = c.writeUntil
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			c.mu.Unlock()
			return 0, rvTimeout{}
		}
		result := int32(rvAgain)
		if !c.blocking || rvReady(c.fd, number) {
			result = rvCall(number, c.fd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
		}
		c.mu.Unlock()
		switch {
		case result == rvAgain:
			time.Sleep(time.Millisecond)
		case result < 0:
			return 0, rvError(result)
		case result == 0 && number == rvRead:
			return 0, io.EOF
		case result == 0:
			return 0, io.ErrShortWrite
		default:
			return int(result), nil
		}
	}
}

func (c *rvConn) Read(buffer []byte) (int, error) { return c.readOrWrite(rvRead, buffer) }

func (c *rvConn) Write(buffer []byte) (int, error) {
	written := 0
	for written < len(buffer) {
		n, err := c.readOrWrite(rvWrite, buffer[written:])
		written += n
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

func (c *rvConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return rvErr(rvCall(rvClose, c.fd, 0, 0))
}

func (c *rvConn) LocalAddr() net.Addr  { return rvEndpoint }
func (c *rvConn) RemoteAddr() net.Addr { return rvEndpoint }

func (c *rvConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readUntil, c.writeUntil = t, t
	return nil
}

func (c *rvConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readUntil = t
	return nil
}

func (c *rvConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeUntil = t
	return nil
}

type rvListener struct{ rvConn }

func (l *rvListener) Addr() net.Addr { return rvEndpoint }

func (l *rvListener) Accept() (net.Conn, error) {
	for {
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return nil, net.ErrClosed
		}
		accepted := chanixCall(rvAccept, l.fd, 0, 0, rvFlags, 0, 0)
		l.mu.Unlock()
		if accepted != rvAgain {
			if err := rvErr(accepted); err != nil {
				return nil, err
			}
			return &rvConn{fd: uintptr(accepted)}, nil
		}
		time.Sleep(time.Millisecond)
	}
}

func rvAbstractSocket(op uint32) (*rvConn, error) {
	fd := rvCall(rvSocket, 1, 1|rvFlags, 0)
	if err := rvErr(fd); err != nil {
		return nil, err
	}
	conn := &rvConn{fd: uintptr(fd)}
	addr := [...]byte{1, 0, 0, 'b', 'e', 'x'}
	if err := rvErr(rvCall(op, conn.fd, uintptr(unsafe.Pointer(&addr[0])), uintptr(len(addr)))); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func rvListenBex() (*rvListener, error) {
	conn, err := rvAbstractSocket(rvBind)
	if err != nil {
		return nil, err
	}
	if err := rvErr(rvCall(rvListen, conn.fd, 4, 0)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &rvListener{rvConn: rvConn{fd: conn.fd}}, nil
}

type rvTerminal struct {
	rvConn
	pid uintptr
}

func (p *rvTerminal) resize(size terminalSize) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return net.ErrClosed
	}
	return rvErr(chanixCall(rvTTY, p.fd, 6, uintptr(unsafe.Pointer(&size)), 8, 0, 0))
}

func (p *rvTerminal) wait() {
	defer func() { <-rvTerminalSlots }()
	for {
		result := chanixCall(rvWait, p.pid, 0, 0, 1, 0, 0)
		if result != 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func (p *rvTerminal) kill() { _ = rvCall(rvKill, p.pid, 9, 0) }

type rvExecString struct {
	ptr, length uint64
}

func rvString(s string) rvExecString {
	return rvExecString{uint64(uintptr(unsafe.Pointer(unsafe.StringData(s)))), uint64(len(s))}
}

const rvMaxTerminals = 3

var rvTerminalSlots = make(chan struct{}, rvMaxTerminals)

func launchTerminal(options launchOptions) (terminal terminalEndpoint, err error) {
	select {
	case rvTerminalSlots <- struct{}{}:
	default:
		return nil, fmt.Errorf("RV32 supports %d live terminal shells: %w", rvMaxTerminals, syscall.EMFILE)
	}
	defer func() {
		if terminal == nil {
			<-rvTerminalSlots
		}
	}()
	argv := options.Command
	if len(argv) == 0 {
		argv = []string{"/bin/sh", "-i"}
	}
	if len(argv) > 16 || len(options.Env) > 14 {
		return nil, errors.New("shell arguments exceed the RV32 process limit")
	}
	var pair [2]uint32
	if err := rvErr(rvCall(rvPty, uintptr(unsafe.Pointer(&pair[0])), 0x80000, 0)); err != nil {
		return nil, fmt.Errorf("open PTY: %w", err)
	}
	master, slave := uintptr(pair[0]), uintptr(pair[1])
	defer rvCall(rvClose, slave, 0, 0)
	p := &rvTerminal{rvConn: rvConn{fd: master, blocking: true}}
	if err := p.resize(terminalSize{Rows: 24, Columns: 80, Width: 640, Height: 384}); err != nil {
		_ = p.Close()
		return nil, err
	}
	args := make([]rvExecString, len(argv))
	for i, arg := range argv {
		args[i] = rvString(arg)
	}
	environment := []string{"TERM=xterm-256color", "COLORTERM=truecolor"}
	for name, value := range options.Env {
		if name != "" && !strings.Contains(name, "=") {
			environment = append(environment, name+"="+value)
		}
	}
	env := make([]rvExecString, len(environment))
	for i, value := range environment {
		env[i] = rvString(value)
	}
	path, cwd := rvString(argv[0]), rvString(options.Cwd)
	stdio := [...]uint64{uint64(slave), uint64(slave), uint64(slave)}
	actions := [...]uint64{
		path.ptr, path.length, uint64(uintptr(unsafe.Pointer(&args[0]))), uint64(len(args)),
		uint64(uintptr(unsafe.Pointer(&env[0]))), uint64(len(env)), cwd.ptr, cwd.length,
		uint64(uintptr(unsafe.Pointer(&stdio[0]))), uint64(len(stdio)), 1, 0,
	}
	pid := rvCall(rvSpawn, uintptr(unsafe.Pointer(&actions[0])), 96, 0)
	runtime.KeepAlive(argv)
	runtime.KeepAlive(environment)
	runtime.KeepAlive(options.Cwd)
	runtime.KeepAlive(args)
	runtime.KeepAlive(env)
	runtime.KeepAlive(stdio)
	if err := rvErr(pid); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("start shell: %w", err)
	}
	p.pid = uintptr(pid)
	return p, nil
}

const historyLimit = 32 << 10
const terminalReadSize = 4 << 10
const maxMessageBytes = 32 << 10

func secureRandom(data []byte) {
	for len(data) != 0 {
		n := rvCall(rvEntropy, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0)
		if n <= 0 {
			panic("CHANIX entropy unavailable")
		}
		data = data[n:]
	}
}
