package term

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Key names and their encoding, after xterm's, with application cursor
// keys and the kitty keyboard protocol when the program asked for them.
// Ported from Parrot's parrot-term.

// Mods are the modifiers held with a key.
type Mods uint8

// Modifiers, as the kitty protocol numbers them.
const (
	Shift Mods = 1 << iota
	Alt
	Ctrl
	Super
)

// key is a key without its modifiers: a character, or one of the named
// keys below.
type key struct {
	char rune
	name string
}

// The kitty protocol's flags.
const (
	kittyDisambiguate = 1
	kittyAlternate    = 4
	kittyAllAsEscapes = 8
	kittyText         = 16
)

var namedKeys = map[string]string{
	"enter": "enter", "return": "enter", "cr": "enter", "tab": "tab", "backspace": "backspace", "bs": "backspace",
	"esc": "esc", "escape": "esc", "up": "up", "down": "down", "left": "left", "right": "right", "home": "home",
	"end": "end", "pageup": "pageup", "pgup": "pageup", "pagedown": "pagedown", "pgdn": "pagedown",
	"insert": "insert", "ins": "insert", "delete": "delete", "del": "delete",
}

// parseKey reads a name such as enter, ctrl+c, shift+tab, alt+left, f5 or
// a.
func parseKey(spec string) (key, Mods, error) {
	parts := strings.Split(spec, "+")
	if spec == "+" {
		parts = []string{"+"}
	} else if strings.HasSuffix(spec, "++") {
		parts = append(strings.Split(strings.TrimSuffix(spec, "++"), "+"), "+")
	}
	var mods Mods
	for _, m := range parts[:len(parts)-1] {
		switch strings.ToLower(m) {
		case "ctrl", "control":
			mods |= Ctrl
		case "alt", "meta", "opt", "option":
			mods |= Alt
		case "shift":
			mods |= Shift
		case "super", "cmd", "win":
			mods |= Super
		default:
			return key{}, 0, fmt.Errorf("%q: %q is not a modifier (ctrl, alt, shift, super)", spec, m)
		}
	}
	last := parts[len(parts)-1]
	lower := strings.ToLower(last)
	if n, ok := namedKeys[lower]; ok {
		return key{name: n}, mods, nil
	}
	if lower == "space" {
		return key{char: ' '}, mods, nil
	}
	var f int
	if _, err := fmt.Sscanf(lower, "f%d", &f); err == nil && f >= 1 && f <= 12 && lower == fmt.Sprintf("f%d", f) {
		return key{name: lower}, mods, nil
	}
	if utf8.RuneCountInString(last) == 1 {
		r, _ := utf8.DecodeRuneInString(last)
		return key{char: r}, mods, nil
	}
	return key{}, 0, fmt.Errorf("%q is not a key: name one such as enter, esc, tab, up, ctrl+c, alt+x, f5 or a", spec)
}

// EncodeKeys turns key names into what pressing them sends a program in
// the given modes.
func EncodeKeys(names []string, m Modes) ([]byte, error) {
	var out []byte
	for _, n := range names {
		k, mods, err := parseKey(n)
		if err != nil {
			return nil, err
		}
		out = encodeKey(out, k, mods, m)
	}
	return out, nil
}

// Paste is what pasting text sends: bracketed when the program asked,
// else with line ends as Enter sends them.
func Paste(text string, m Modes) []byte {
	if m.BracketedPaste {
		// Nothing pasted may end the bracket early.
		return []byte("\x1b[200~" + strings.ReplaceAll(text, "\x1b", "") + "\x1b[201~")
	}
	return []byte(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\r"), "\n", "\r"))
}

func encodeKey(out []byte, k key, mods Mods, m Modes) []byte {
	if m.Kitty&(kittyDisambiguate|kittyAllAsEscapes) != 0 {
		if b, ok := kittyKey(k, mods, m.Kitty); ok {
			return append(out, b...)
		}
	}
	mp := 1 + int(mods)
	letter := func(c byte, app bool) []byte {
		switch {
		case mods != 0:
			return fmt.Appendf(out, "\x1b[1;%d%c", mp, c)
		case app:
			return append(out, 0x1b, 'O', c)
		}
		return append(out, 0x1b, '[', c)
	}
	tilde := func(n int) []byte {
		if mods != 0 {
			return fmt.Appendf(out, "\x1b[%d;%d~", n, mp)
		}
		return fmt.Appendf(out, "\x1b[%d~", n)
	}
	alt := func() {
		if mods&Alt != 0 {
			out = append(out, 0x1b)
		}
	}
	switch k.name {
	case "":
		c := k.char
		if mods&Shift != 0 {
			c = unicode.ToUpper(c)
		}
		alt()
		if mods&Ctrl != 0 {
			if b, ok := ctrlByte(c); ok {
				return append(out, b)
			}
		}
		return utf8.AppendRune(out, c)
	case "enter":
		alt()
		if m.Newline {
			return append(out, '\r', '\n')
		}
		return append(out, '\r')
	case "tab":
		if mods&Shift != 0 {
			return append(out, "\x1b[Z"...)
		}
		alt()
		return append(out, '\t')
	case "backspace":
		alt()
		if mods&Ctrl != 0 {
			return append(out, 0x08)
		}
		return append(out, 0x7f)
	case "esc":
		alt()
		return append(out, 0x1b)
	case "up":
		return letter('A', m.AppCursor)
	case "down":
		return letter('B', m.AppCursor)
	case "right":
		return letter('C', m.AppCursor)
	case "left":
		return letter('D', m.AppCursor)
	case "home":
		return letter('H', m.AppCursor)
	case "end":
		return letter('F', m.AppCursor)
	case "insert":
		return tilde(2)
	case "delete":
		return tilde(3)
	case "pageup":
		return tilde(5)
	case "pagedown":
		return tilde(6)
	case "f1", "f2", "f3", "f4":
		return letter("PQRS"[k.name[1]-'1'], true)
	}
	codes := map[string]int{"f5": 15, "f6": 17, "f7": 18, "f8": 19, "f9": 20, "f10": 21, "f11": 23, "f12": 24}
	return tilde(codes[k.name])
}

// ctrlByte is the control character of Ctrl and c, in xterm's table.
func ctrlByte(c rune) (byte, bool) {
	switch {
	case c >= 'a' && c <= 'z':
		return byte(c-'a') + 1, true
	case c >= 'A' && c <= 'Z':
		return byte(c-'A') + 1, true
	}
	switch c {
	case '@', ' ', '2':
		return 0, true
	case '[', '3':
		return 0x1b, true
	case '\\', '4':
		return 0x1c, true
	case ']', '5':
		return 0x1d, true
	case '^', '6':
		return 0x1e, true
	case '_', '/', '7':
		return 0x1f, true
	case '?', '8':
		return 0x7f, true
	}
	return 0, false
}

// kittyKey encodes a key as CSI u, or answers false when the legacy
// encoding applies under the flags.
func kittyKey(k key, mods Mods, flags int) ([]byte, bool) {
	all := flags&kittyAllAsEscapes != 0
	mp := 1 + int(mods)
	csiU := func(code rune, shifted rune, text rune) []byte {
		b := fmt.Appendf(nil, "\x1b[%d", code)
		if shifted != 0 && flags&kittyAlternate != 0 {
			b = fmt.Appendf(b, ":%d", shifted)
		}
		withText := text != 0 && all && flags&kittyText != 0
		if mp != 1 || withText {
			b = fmt.Appendf(b, ";%d", mp)
		}
		if withText {
			b = fmt.Appendf(b, ";%d", text)
		}
		return append(b, 'u')
	}
	switch k.name {
	case "":
		plain := mods&^Shift == 0
		if plain && !all {
			return nil, false
		}
		base := unicode.ToLower(k.char)
		var shifted, text rune
		if mods&Shift != 0 && base != k.char {
			shifted = k.char
		}
		if plain {
			text = k.char
		}
		return csiU(base, shifted, text), true
	case "esc":
		return csiU(27, 0, 0), true
	case "enter", "tab", "backspace":
		if mods == 0 && !all {
			return nil, false
		}
		return csiU(map[string]rune{"enter": 13, "tab": 9, "backspace": 127}[k.name], 0, 0), true
	}
	// Functional keys keep the legacy CSI forms, which kitty shares.
	return nil, false
}
