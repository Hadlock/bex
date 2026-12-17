
.section .text.chanix_clock,"ax",@progbits
.globl chanix_clock
chanix_clock:
    mv a1, a0
    li a0, 1
    li a7, 0x38
    ecall
    ret

.section .text.chanix_sleep,"ax",@progbits
.globl chanix_sleep
chanix_sleep:
    li a1, 0
    li a2, 0
    li a7, 0x39
    ecall
    ret
