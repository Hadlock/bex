.section .text.chanix_unix_call,"ax",@progbits
.globl chanix_unix_call
chanix_unix_call:
    mv a7, a0
    mv a0, a1
    mv a1, a2
    mv a2, a3
    mv a3, a4
    li a4, 0
    li a5, 0
    ecall
    ret
