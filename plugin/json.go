package plugin

import (
	"strconv"
	"unicode/utf8"
)

// The module writes its JSON by hand (encoding/json would bring reflect and fmt into it).

// jstr appends s as a JSON string.
func jstr(b []byte, s string) []byte {
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			switch {
			case c == '"' || c == '\\':
				b = append(b, '\\', c)
			case c == '\n':
				b = append(b, '\\', 'n')
			case c == '\r':
				b = append(b, '\\', 'r')
			case c == '\t':
				b = append(b, '\\', 't')
			case c < 0x20:
				b = append(b, '\\', 'u', '0', '0', hexd[c>>4], hexd[c&15])
			default:
				b = append(b, c)
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			b = append(b, `�`...)
		} else {
			b = append(b, s[i:i+n]...)
		}
		i += n
	}
	return append(b, '"')
}

const hexd = "0123456789abcdef"

// jkey appends ,"key": (no comma when b ends with '{').
func jkey(b []byte, k string) []byte {
	if len(b) > 0 && b[len(b)-1] != '{' && b[len(b)-1] != '[' {
		b = append(b, ',')
	}
	b = append(b, '"')
	b = append(b, k...)
	return append(b, '"', ':')
}

func jfield(b []byte, k, v string) []byte { return jstr(jkey(b, k), v) }

func jbool(b []byte, k string, v bool) []byte { return strconv.AppendBool(jkey(b, k), v) }

func jint(b []byte, k string, v int64) []byte { return strconv.AppendInt(jkey(b, k), v, 10) }

// numeric: s is a JSON integer as Telegram's ids are ("-1001234567890").
func numeric(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !(s[i] >= '0' && s[i] <= '9' || i == 0 && s[i] == '-' && len(s) > 1) {
			return false
		}
	}
	return true
}

// utf16Slice is s's part from UTF-16 unit off, len n (Telegram's entities count so); ok false when out of range.
func utf16Slice(s string, off, n int) (string, bool) {
	u, start, end := 0, -1, -1
	for i, r := range s {
		if u == off {
			start = i
		}
		if u == off+n {
			end = i
			break
		}
		if r >= 0x10000 {
			u += 2
		} else {
			u++
		}
	}
	if start < 0 && u == off {
		start = len(s)
	}
	if end < 0 && u == off+n {
		end = len(s)
	}
	if start < 0 || end < start {
		return "", false
	}
	return s[start:end], true
}

// utf16Len: s's length in UTF-16 units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
