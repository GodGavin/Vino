#include "textflag.h"

// func Add(a, b int) int
TEXT ·Add(SB), NOSPLIT, $0-24
	MOVQ a+0(FP), AX
	MOVQ b+8(FP), BX
	ADDQ BX, AX
	MOVQ AX, ret+16(FP)
	RET

// func AddBias(a int) int
TEXT ·AddBias(SB), NOSPLIT, $0-16
	MOVQ a+0(FP), AX
	ADDQ ·bias(SB), AX
	MOVQ AX, ret+8(FP)
	RET

// func CallGo(x int) int
TEXT ·CallGo(SB), NOSPLIT, $16-16
	MOVQ x+0(FP), AX
	MOVQ AX, 0(SP)
	CALL ·helper(SB)
	MOVQ 8(SP), AX
	MOVQ AX, ret+8(FP)
	RET
