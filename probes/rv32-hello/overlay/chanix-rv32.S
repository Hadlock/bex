.section .text.start,"ax",@progbits
.globl _start
_start:
    .option push
    .option norelax
    la gp, __global_pointer$
    .option pop
    mv a0, sp
    tail chanix_go_start

.section .text.chanix_write,"ax",@progbits
.globl chanix_write
chanix_write:
    mv a1, a0
    li a0, 1
    li a2, 1
    li a7, 0x54
    ecall
    ret

.section .text.chanix_exit,"ax",@progbits
.globl chanix_exit
chanix_exit:
    li a7, 0
    ecall
    unimp

.section .note.chanix,"a",@note
.balign 4
.long 8, 32, 1
.ascii "CHANIX\0\0"
.long 2, 0, 1, 0
.quad 0, 0
