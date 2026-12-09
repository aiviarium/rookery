// Package rank orders things by hand, such as issues on a board or the
// pages under a page. A rank is a string of base-62 digits that compare
// byte by byte (0-9, A-Z, a-z in ASCII order) and never ends in 0, so
// there is always another between two: moving a thing writes only its own
// rank.
package rank

import "strings"

const digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// Between is a rank after a and before b, where "" for a is the start and
// "" for b the end. a must sort before b.
//
// At either end it steps one digit instead of halving the gap, since
// boards add most issues at the top or the bottom: ranks then grow a digit
// in about thirty adds, not six.
func Between(a, b string) string {
	if a == "" && b != "" {
		for i := 0; i < len(b); i++ {
			if d := strings.IndexByte(digits, b[i]); d > 1 {
				return b[:i] + string(digits[d-1])
			}
		}
	}
	if b == "" && a != "" {
		for i := 0; i < len(a); i++ {
			if d := strings.IndexByte(digits, a[i]); d < len(digits)-1 {
				return a[:i] + string(digits[d+1])
			}
		}
	}
	return midpoint(a, b)
}

func midpoint(a, b string) string {
	if b != "" {
		// Keep the digits a and b share; a past its end reads as 0s.
		n := 0
		for n < len(b) && digitAt(a, n) == b[n] {
			n++
		}
		if n > 0 {
			rest := ""
			if n < len(a) {
				rest = a[n:]
			}
			return b[:n] + midpoint(rest, b[n:])
		}
	}
	da, db := 0, len(digits)
	if a != "" {
		da = strings.IndexByte(digits, a[0])
	}
	if b != "" {
		db = strings.IndexByte(digits, b[0])
	}
	if db-da > 1 {
		return string(digits[(da+db)/2])
	}
	// The first digits are neighbours: b's first digit alone is between
	// when b goes on, else go on after a's first digit.
	if len(b) > 1 {
		return b[:1]
	}
	rest := ""
	if len(a) > 1 {
		rest = a[1:]
	}
	return string(digits[da]) + midpoint(rest, "")
}

func digitAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return '0'
}

// Spread is n ranks in ascending order, evenly spaced: for rekeying a whole
// group. Width is one more digit than n+1 needs, so the gaps are wide; a
// rank drops its trailing zeros, which order and uniqueness keep.
func Spread(n int) []string {
	if n < 1 {
		return nil
	}
	w := 1
	total := int64(len(digits))
	for total <= int64(n+1) {
		total *= int64(len(digits))
		w++
	}
	w++
	total *= int64(len(digits))
	out := make([]string, n)
	for i := 1; i <= n; i++ {
		v := int64(i) * total / int64(n+1)
		b := make([]byte, w)
		for j := w - 1; j >= 0; j-- {
			b[j] = digits[v%int64(len(digits))]
			v /= int64(len(digits))
		}
		out[i-1] = strings.TrimRight(string(b), "0")
	}
	return out
}

// validRank reports whether s is a rank Between could have made.
func validRank(s string) bool {
	if s == "" || len(s) > 512 || s[len(s)-1] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(digits, s[i]) < 0 {
			return false
		}
	}
	return true
}
