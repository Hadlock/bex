.section .text.chanix_read_bytes,"ax",@progbits
.globl chanix_read_bytes
chanix_read_bytes:
    li a7, 0x53
    ecall
    ret

.section .text.chanix_write_bytes,"ax",@progbits
.globl chanix_write_bytes
chanix_write_bytes:
    li a7, 0x54
    ecall
    ret
