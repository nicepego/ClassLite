// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

// Browser KeyboardEvent.code -> Windows virtual-key code (and whether it is
// an "extended" key). Physical keys, so the student's own input method
// (注音 etc.) works as if typed on this keyboard.

var namedKeys = map[string]struct {
	vk  uint16
	ext bool
}{
	"Enter": {0x0D, false}, "NumpadEnter": {0x0D, true}, "Escape": {0x1B, false},
	"Backspace": {0x08, false}, "Tab": {0x09, false}, "Space": {0x20, false},
	"ShiftLeft": {0xA0, false}, "ShiftRight": {0xA1, false},
	"ControlLeft": {0xA2, false}, "ControlRight": {0xA3, true},
	"AltLeft": {0xA4, false}, "AltRight": {0xA5, true},
	"MetaLeft": {0x5B, true}, "MetaRight": {0x5C, true}, "ContextMenu": {0x5D, true},
	"CapsLock": {0x14, false}, "NumLock": {0x90, true}, "ScrollLock": {0x91, false},
	"PrintScreen": {0x2C, true}, "Pause": {0x13, false},
	"ArrowLeft": {0x25, true}, "ArrowUp": {0x26, true}, "ArrowRight": {0x27, true}, "ArrowDown": {0x28, true},
	"Insert": {0x2D, true}, "Delete": {0x2E, true}, "Home": {0x24, true}, "End": {0x23, true},
	"PageUp": {0x21, true}, "PageDown": {0x22, true},
	"Minus": {0xBD, false}, "Equal": {0xBB, false}, "BracketLeft": {0xDB, false}, "BracketRight": {0xDD, false},
	"Backslash": {0xDC, false}, "Semicolon": {0xBA, false}, "Quote": {0xDE, false}, "Backquote": {0xC0, false},
	"Comma": {0xBC, false}, "Period": {0xBE, false}, "Slash": {0xBF, false}, "IntlBackslash": {0xE2, false},
	"NumpadMultiply": {0x6A, false}, "NumpadAdd": {0x6B, false}, "NumpadSubtract": {0x6D, false},
	"NumpadDecimal": {0x6E, false}, "NumpadDivide": {0x6F, true},
}

func vkFor(code string) (vk uint16, ext, ok bool) {
	if k, found := namedKeys[code]; found {
		return k.vk, k.ext, true
	}
	switch {
	case len(code) == 4 && code[:3] == "Key" && code[3] >= 'A' && code[3] <= 'Z':
		return uint16(code[3]), false, true
	case len(code) == 6 && code[:5] == "Digit" && code[5] >= '0' && code[5] <= '9':
		return uint16(code[5]), false, true
	case len(code) == 7 && code[:6] == "Numpad" && code[6] >= '0' && code[6] <= '9':
		return 0x60 + uint16(code[6]-'0'), false, true
	case len(code) >= 2 && code[0] == 'F':
		n := 0
		for _, ch := range code[1:] {
			if ch < '0' || ch > '9' {
				return 0, false, false
			}
			n = n*10 + int(ch-'0')
		}
		if n >= 1 && n <= 24 {
			return 0x6F + uint16(n), false, true
		}
	}
	return 0, false, false
}
