//go:build systema && riscv64 && !bex_rv32

#include "textflag.h"

// CHANIX ABI 2.0 PTY_CREATE(pair, cloexec, 0, 0, 0, 0).
TEXT ·chanixPTYCreate(SB), NOSPLIT, $0-16
	MOV pair+0(FP), A0
	MOV $0x80000, A1
	MOV ZERO, A2
	MOV ZERO, A3
	MOV ZERO, A4
	MOV ZERO, A5
	MOV $0x0c0, A7
	ECALL
	MOV A0, ret+8(FP)
	RET
