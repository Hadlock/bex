package main

import (
	"fmt"
	"strings"
)

var functionKeys = map[string]string{
	"f1": "\x1bOP", "f2": "\x1bOQ", "f3": "\x1bOR", "f4": "\x1bOS",
	"f5": "\x1b[15~", "f6": "\x1b[17~", "f7": "\x1b[18~", "f8": "\x1b[19~",
	"f9": "\x1b[20~", "f10": "\x1b[21~", "f11": "\x1b[23~", "f12": "\x1b[24~",
}

func functionKey(key, mods string) string {
	sequence := functionKeys[strings.TrimPrefix(strings.ToLower(key), "key_")]
	if sequence == "" {
		return ""
	}
	modifier := 1
	if strings.Contains(mods, "shift") {
		modifier++
	}
	if strings.Contains(mods, "alt") || strings.Contains(mods, "option") {
		modifier += 2
	}
	if strings.Contains(mods, "ctrl") {
		modifier += 4
	}
	if modifier == 1 {
		return sequence
	}
	if sequence[1] == 'O' {
		return fmt.Sprintf("\x1b[1;%d%c", modifier, sequence[2])
	}
	return fmt.Sprintf("%s;%d~", strings.TrimSuffix(sequence, "~"), modifier)
}
