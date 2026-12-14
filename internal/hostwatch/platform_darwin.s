#include "textflag.h"

TEXT mach_host_self_trampoline<>(SB),NOSPLIT,$0-0
	JMP libc_mach_host_self(SB)
GLOBL ·machHostSelfAddr(SB), RODATA, $8
DATA ·machHostSelfAddr(SB)/8, $mach_host_self_trampoline<>(SB)

TEXT host_info_trampoline<>(SB),NOSPLIT,$0-0
	JMP libc_host_info(SB)
GLOBL ·hostInfoAddr(SB), RODATA, $8
DATA ·hostInfoAddr(SB)/8, $host_info_trampoline<>(SB)

TEXT host_statistics_trampoline<>(SB),NOSPLIT,$0-0
	JMP libc_host_statistics(SB)
GLOBL ·hostStatisticsAddr(SB), RODATA, $8
DATA ·hostStatisticsAddr(SB)/8, $host_statistics_trampoline<>(SB)

TEXT host_statistics64_trampoline<>(SB),NOSPLIT,$0-0
	JMP libc_host_statistics64(SB)
GLOBL ·hostStatistics64Addr(SB), RODATA, $8
DATA ·hostStatistics64Addr(SB)/8, $host_statistics64_trampoline<>(SB)
