#include "textflag.h"

TEXT ·chromeARM64Entries(SB), NOSPLIT, $0-32
	MOVD $chromeRoundBoxNative<>(SB), R0
	MOVD R0, round+0(FP)
	MOVD $chromeLineNative<>(SB), R0
	MOVD R0, line+8(FP)
	MOVD $chromeTextFormatNative<>(SB), R0
	MOVD R0, textFormat+16(FP)
	MOVD $chromeTextLayoutNative<>(SB), R0
	MOVD R0, textLayout+24(FP)
	RET

// Called by SyscallN on the native stack. R0 is the COM method address,
// and R1 points to the eight-byte argument words, starting with this.
// Leaf tail calls retain the return address set by the Windows syscall stub.
TEXT chromeRoundBoxNative<>(SB), NOSPLIT|NOFRAME, $0-0
	MOVD R0, R16
	MOVD R1, R9
	MOVD 0(R9), R0       // this
	MOVD 8(R9), R1       // rectangle
	MOVD 16(R9), R2      // brush
	FMOVS 24(R9), F0     // stroke width
	MOVD 32(R9), R3      // stroke style
	JMP (R16)

TEXT chromeLineNative<>(SB), NOSPLIT|NOFRAME, $0-0
	MOVD R0, R16
	MOVD R1, R9
	MOVD 0(R9), R0       // this
	FMOVS 8(R9), F0      // start.x
	FMOVS 12(R9), F1     // start.y
	FMOVS 16(R9), F2     // end.x
	FMOVS 20(R9), F3     // end.y
	MOVD 24(R9), R1      // brush
	FMOVS 32(R9), F4     // stroke width
	MOVD 40(R9), R2      // stroke style
	JMP (R16)

TEXT chromeTextFormatNative<>(SB), NOSPLIT|NOFRAME, $0-0
	MOVD R0, R16
	MOVD R1, R9
	MOVD 0(R9), R0       // this
	MOVD 8(R9), R1       // font family name
	MOVD 16(R9), R2      // font collection
	MOVD 24(R9), R3      // weight
	MOVD 32(R9), R4      // style
	MOVD 40(R9), R5      // stretch
	FMOVS 48(R9), F0     // font size
	MOVD 56(R9), R6      // locale
	MOVD 64(R9), R7      // result
	JMP (R16)

TEXT chromeTextLayoutNative<>(SB), NOSPLIT|NOFRAME, $0-0
	MOVD R0, R16
	MOVD R1, R9
	MOVD 0(R9), R0       // this
	MOVD 8(R9), R1       // text
	MOVD 16(R9), R2      // length
	MOVD 24(R9), R3      // format
	FMOVS 32(R9), F0     // max width
	FMOVS 40(R9), F1     // max height
	MOVD 48(R9), R4      // result
	JMP (R16)
