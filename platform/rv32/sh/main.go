//go:build bex_rv32 && tinygo

// Command sh provides an interactive shell for the CHANIX RV32 package runtime.
package main

import (
	"runtime"
	"strings"
	"time"
	"unsafe"
)

const (
	sysSpawn  = 0x006
	sysWait   = 0x007
	sysRead   = 0x053
	sysWrite  = 0x054
	sysGetcwd = 0x06e
)

//go:linkname chanixCall bex_chanix_call
func chanixCall(number uint32, a0, a1, a2, a3, a4, a5 uintptr) int32

func call(number uint32, a0, a1, a2 uintptr) int32 {
	return chanixCall(number, a0, a1, a2, 0, 0, 0)
}

func printTo(fd uintptr, message string) {
	for len(message) > 0 {
		n := call(sysWrite, fd, uintptr(unsafe.Pointer(unsafe.StringData(message))), uintptr(len(message)))
		runtime.KeepAlive(message)
		if n > 0 {
			message = message[n:]
		} else if n == -11 {
			time.Sleep(time.Millisecond)
		} else {
			return
		}
	}
}

func main() {
	printTo(1, "Bluetail RV32 shell (help for commands)\n")
	var line [512]byte
	for {
		printTo(1, "korvo-1$ ")
		n := call(sysRead, 0, uintptr(unsafe.Pointer(&line[0])), uintptr(len(line)))
		if n <= 0 {
			return
		}
		words, ok := splitCommand(strings.TrimRight(string(line[:n]), "\r\n"))
		if !ok {
			printTo(2, "sh: unfinished quote, escape, or unsupported operator\n")
			continue
		}
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "exit":
			return
		case "help":
			printTo(1, "Builtins: help, echo [-n], pwd, uname [-s|-m|-a], exit\n")
			printTo(1, "Run packaged commands by name or absolute /bin path.\n")
		case "echo":
			args := words[1:]
			suffix := "\n"
			if len(args) != 0 && args[0] == "-n" {
				args, suffix = args[1:], ""
			}
			printTo(1, strings.Join(args, " ")+suffix)
		case "pwd":
			var cwd [256]byte
			length := call(sysGetcwd, uintptr(unsafe.Pointer(&cwd[0])), uintptr(len(cwd)), 0)
			if length > 0 {
				printTo(1, string(cwd[:length-1])+"\n")
			} else {
				printTo(2, "sh: working directory unavailable\n")
			}
		case "uname":
			switch {
			case len(words) == 1 || len(words) == 2 && words[1] == "-s":
				printTo(1, "CHANIX\n")
			case len(words) == 2 && words[1] == "-m":
				printTo(1, "riscv32\n")
			case len(words) == 2 && words[1] == "-a":
				printTo(1, "CHANIX esp32-s31 riscv32\n")
			default:
				printTo(2, "usage: uname [-s|-m|-a]\n")
			}
		default:
			launch(words)
		}
	}
}

func splitCommand(line string) ([]string, bool) {
	var words []string
	var word strings.Builder
	var quote byte
	started := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case c == '\\' && quote != '\'':
			i++
			if i == len(line) {
				return nil, false
			}
			word.WriteByte(line[i])
			started = true
		case quote != 0:
			word.WriteByte(c)
		case c == '\'' || c == '"':
			quote = c
			started = true
		case c == ' ' || c == '\t':
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		case strings.ContainsRune("|&;<>`$", rune(c)):
			return nil, false
		default:
			word.WriteByte(c)
			started = true
		}
	}
	if started {
		words = append(words, word.String())
	}
	return words, quote == 0
}

type execString struct {
	pointer, length uint64
}

func argument(s string) execString {
	return execString{uint64(uintptr(unsafe.Pointer(unsafe.StringData(s)))), uint64(len(s))}
}

func launch(words []string) {
	if len(words) > 16 {
		printTo(2, "sh: too many arguments\n")
		return
	}
	command := words[0]
	if !strings.Contains(command, "/") {
		command = "/bin/" + command
	}
	path := argument(command)
	args := make([]execString, len(words))
	for i, word := range words {
		args[i] = argument(word)
	}
	stdio := [3]uint64{0, 1, 2}
	actions := [...]uint64{
		path.pointer, path.length, uint64(uintptr(unsafe.Pointer(&args[0]))), uint64(len(args)),
		0, 0, 0, 0, uint64(uintptr(unsafe.Pointer(&stdio[0]))), 3, 0, 0,
	}
	pid := call(sysSpawn, uintptr(unsafe.Pointer(&actions[0])), 96, 0)
	runtime.KeepAlive(command)
	runtime.KeepAlive(words)
	runtime.KeepAlive(args)
	runtime.KeepAlive(stdio)
	if pid < 0 {
		printTo(2, "sh: cannot run "+words[0]+"\n")
		return
	}
	_ = call(sysWait, uintptr(pid), 0, 0)
}
