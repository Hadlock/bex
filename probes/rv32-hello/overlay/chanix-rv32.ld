ENTRY(_start)
PHDRS {
  text PT_LOAD FLAGS(5);
  data PT_LOAD FLAGS(6);
  abi PT_NOTE FLAGS(4);
}
SECTIONS {
  . = 0x40000000;
  .text : { KEEP(*(.text.start)) *(.text .text.*) } :text
  .rodata : { *(.rodata .rodata.* .srodata .srodata.*) } :text
  .note.chanix : { KEEP(*(.note.chanix)) } :text :abi
  . = ALIGN(4096);
  .data : {
    PROVIDE(__global_pointer$ = . + 0x800);
    *(.data .data.* .sdata .sdata.*)
  } :data
  .bss (NOLOAD) : { *(.sbss .sbss.* .bss .bss.*) *(COMMON) } :data
}
