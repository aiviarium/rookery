package term

// Plain is output without its escape sequences and control characters,
// but for newlines and tabs: the text a program printed, to look for words
// in.
func Plain(p []byte) []byte {
	out := make([]byte, 0, len(p))
	for i := 0; i < len(p); i++ {
		b := p[i]
		switch {
		case b == 0x1b && i+1 < len(p):
			i = skipEscape(p, i+1)
		case b == '\n' || b == '\t':
			out = append(out, b)
		case b < 0x20 || b == 0x7f:
		default:
			out = append(out, b)
		}
	}
	return out
}

// skipEscape returns the index of the last byte of the sequence whose
// introducer follows ESC at i.
func skipEscape(p []byte, i int) int {
	switch p[i] {
	case '[':
		for j := i + 1; j < len(p); j++ {
			if p[j] >= 0x40 && p[j] <= 0x7e {
				return j
			}
		}
		return len(p) - 1
	case ']', 'P', 'X', '^', '_':
		for j := i + 1; j < len(p); j++ {
			if p[j] == 0x07 && p[i] == ']' {
				return j
			}
			if p[j] == 0x1b && j+1 < len(p) && p[j+1] == '\\' {
				return j + 1
			}
		}
		return len(p) - 1
	case '(', ')', '*', '+', '#', '%', ' ':
		return min(i+1, len(p)-1)
	}
	return i
}
