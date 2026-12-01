//go:build windows

package main

import (
	"unicode/utf16"
	"unicode/utf8"

	"remoteassist/proto"
)

// Injected input goes through SendInput like any other input device. The
// client's own mouse and keyboard are never blocked.

func mouseMove(mon proto.Monitor, nx, ny float64) {
	vx := GetSystemMetrics(SM_XVIRTUALSCREEN)
	vy := GetSystemMetrics(SM_YVIRTUALSCREEN)
	vw := GetSystemMetrics(SM_CXVIRTUALSCREEN)
	vh := GetSystemMetrics(SM_CYVIRTUALSCREEN)
	if vw <= 1 || vh <= 1 {
		return
	}
	px := float64(mon.X) + clamp01(nx)*float64(mon.W-1)
	py := float64(mon.Y) + clamp01(ny)*float64(mon.H-1)
	ax := int32((px - float64(vx)) * 65535 / float64(vw-1))
	ay := int32((py - float64(vy)) * 65535 / float64(vh-1))
	var in INPUT
	in.Type = INPUT_MOUSE
	mi := in.mouse()
	mi.Dx, mi.Dy = ax, ay
	mi.Flags = MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE | MOUSEEVENTF_VIRTUALDESK
	SendInput([]INPUT{in})
}

func mouseButton(button int, down bool) {
	var in INPUT
	in.Type = INPUT_MOUSE
	mi := in.mouse()
	switch button {
	case 0:
		mi.Flags = MOUSEEVENTF_LEFTDOWN
		if !down {
			mi.Flags = MOUSEEVENTF_LEFTUP
		}
	case 1:
		mi.Flags = MOUSEEVENTF_MIDDLEDOWN
		if !down {
			mi.Flags = MOUSEEVENTF_MIDDLEUP
		}
	case 2:
		mi.Flags = MOUSEEVENTF_RIGHTDOWN
		if !down {
			mi.Flags = MOUSEEVENTF_RIGHTUP
		}
	case 3, 4:
		mi.Flags = MOUSEEVENTF_XDOWN
		if !down {
			mi.Flags = MOUSEEVENTF_XUP
		}
		mi.MouseData = XBUTTON1
		if button == 4 {
			mi.MouseData = XBUTTON2
		}
	default:
		return
	}
	SendInput([]INPUT{in})
}

func mouseWheel(dx, dy int) {
	var ins []INPUT
	if dy != 0 {
		var in INPUT
		in.Type = INPUT_MOUSE
		mi := in.mouse()
		mi.Flags = MOUSEEVENTF_WHEEL
		mi.MouseData = uint32(int32(-dy * WHEEL_DELTA)) // browser: positive = down; Windows: positive = up
		ins = append(ins, in)
	}
	if dx != 0 {
		var in INPUT
		in.Type = INPUT_MOUSE
		mi := in.mouse()
		mi.Flags = MOUSEEVENTF_HWHEEL
		mi.MouseData = uint32(int32(dx * WHEEL_DELTA))
		ins = append(ins, in)
	}
	SendInput(ins)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

type vkEntry struct {
	vk  uint16
	ext bool
}

var vkMap = map[string]vkEntry{
	"Backspace": {0x08, false}, "Tab": {0x09, false}, "Enter": {0x0D, false}, "NumpadEnter": {0x0D, true},
	"ShiftLeft": {0xA0, false}, "ShiftRight": {0xA1, false}, "ControlLeft": {0xA2, false}, "ControlRight": {0xA3, true},
	"AltLeft": {0xA4, false}, "AltRight": {0xA5, true}, "MetaLeft": {0x5B, true}, "MetaRight": {0x5C, true}, "ContextMenu": {0x5D, true},
	"Pause": {0x13, false}, "CapsLock": {0x14, false}, "Escape": {0x1B, false}, "Space": {0x20, false},
	"PageUp": {0x21, true}, "PageDown": {0x22, true}, "End": {0x23, true}, "Home": {0x24, true},
	"ArrowLeft": {0x25, true}, "ArrowUp": {0x26, true}, "ArrowRight": {0x27, true}, "ArrowDown": {0x28, true},
	"PrintScreen": {0x2C, true}, "Insert": {0x2D, true}, "Delete": {0x2E, true},
	"NumLock": {0x90, true}, "ScrollLock": {0x91, false},
	"Minus": {0xBD, false}, "Equal": {0xBB, false}, "BracketLeft": {0xDB, false}, "BracketRight": {0xDD, false},
	"Backslash": {0xDC, false}, "Semicolon": {0xBA, false}, "Quote": {0xDE, false}, "Backquote": {0xC0, false},
	"Comma": {0xBC, false}, "Period": {0xBE, false}, "Slash": {0xBF, false}, "IntlBackslash": {0xE2, false},
	"NumpadMultiply": {0x6A, false}, "NumpadAdd": {0x6B, false}, "NumpadSubtract": {0x6D, false},
	"NumpadDecimal": {0x6E, false}, "NumpadDivide": {0x6F, true},
	"AudioVolumeMute": {0xAD, true}, "AudioVolumeDown": {0xAE, true}, "AudioVolumeUp": {0xAF, true},
}

func init() {
	for i := 0; i < 26; i++ {
		vkMap["Key"+string(rune('A'+i))] = vkEntry{uint16(0x41 + i), false}
	}
	for i := 0; i < 10; i++ {
		vkMap["Digit"+string(rune('0'+i))] = vkEntry{uint16(0x30 + i), false}
		vkMap["Numpad"+string(rune('0'+i))] = vkEntry{uint16(0x60 + i), false}
	}
	for i := 1; i <= 24; i++ {
		vkMap["F"+itoa(i)] = vkEntry{uint16(0x70 + i - 1), false}
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

// keyEvent injects a key by its physical KeyboardEvent.code. Keys without a
// virtual-key mapping fall back to a Unicode character event on key down.
func keyEvent(code, key string, down bool) {
	if e, ok := vkMap[code]; ok {
		var in INPUT
		in.Type = INPUT_KEYBOARD
		k := in.kbd()
		k.Vk = e.vk
		k.Scan = uint16(MapVirtualKey(uint32(e.vk), MAPVK_VK_TO_VSC))
		if e.ext {
			k.Flags |= KEYEVENTF_EXTENDEDKEY
		}
		if !down {
			k.Flags |= KEYEVENTF_KEYUP
		}
		SendInput([]INPUT{in})
		return
	}
	if !down || utf8.RuneCountInString(key) != 1 {
		return
	}
	r, _ := utf8.DecodeRuneInString(key)
	var units []uint16
	if r > 0xFFFF {
		a, b := utf16.EncodeRune(r)
		units = []uint16{uint16(a), uint16(b)}
	} else {
		units = []uint16{uint16(r)}
	}
	var ins []INPUT
	for _, u := range units {
		var dn, up INPUT
		dn.Type, up.Type = INPUT_KEYBOARD, INPUT_KEYBOARD
		dn.kbd().Scan, up.kbd().Scan = u, u
		dn.kbd().Flags = KEYEVENTF_UNICODE
		up.kbd().Flags = KEYEVENTF_UNICODE | KEYEVENTF_KEYUP
		ins = append(ins, dn, up)
	}
	SendInput(ins)
}
