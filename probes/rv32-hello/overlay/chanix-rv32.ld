ENTRY(_start)
PROVIDE(__chanix_heap_bytes = 0);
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
    _globals_start = .;
    PROVIDE(__global_pointer$ = . + 0x800);
    *(.data .data.* .sdata .sdata.*)
  } :data
  .bss (NOLOAD) : { *(.sbss .sbss.* .bss .bss.*) *(COMMON) _globals_end = .; } :data
  . = ALIGN(16);
  .heap (NOLOAD) : { _heap_start = .; . += __chanix_heap_bytes; _heap_end = .; } :data
  _stack_top = 0;
}
