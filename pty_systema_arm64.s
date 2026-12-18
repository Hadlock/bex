//go:build systema && arm64 && !bex_rv32

#include "textflag.h"

// CHANIX ABI 2.0 PTY_CREATE(pair, cloexec, 0, 0, 0, 0).
TEXT ·chanixPTYCreate(SB), NOSPLIT, $0-16
	MOVD pair+0(FP), R0
	MOVD $0x80000, R1
	MOVD ZR, R2
	MOVD ZR, R3
	MOVD ZR, R4
	MOVD ZR, R5
	MOVD $0x0c0, R8
	SVC
	MOVD R0, ret+8(FP)
	RET
