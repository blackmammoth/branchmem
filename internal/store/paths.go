package store

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Branch names can have characters Windows won't take in file names
// (< > : " | ? * \), and names like CON or NUL. Those get percent-encoded,
// one path component at a time. "%" is encoded too so it can be decoded.

const unsafeChars = `%<>:"|?*\`

var reserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM0": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT0": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func encodeComponent(c string) string {
	var b strings.Builder
	for i := 0; i < len(c); i++ {
		ch := c[i]
		if ch < 0x20 || ch == 0x7f || strings.IndexByte(unsafeChars, ch) >= 0 {
			fmt.Fprintf(&b, "%%%02X", ch)
		} else {
			b.WriteByte(ch)
		}
	}
	s := b.String()
	if s == "" {
		return s
	}
	stem := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	if reserved[stem] {
		s = fmt.Sprintf("%%%02X", s[0]) + s[1:]
	}
	// windows drops trailing dots and spaces. ".assets" is used for attachments.
	if last := s[len(s)-1]; last == '.' || last == ' ' || strings.HasSuffix(s, ".assets") {
		s = s[:len(s)-1] + fmt.Sprintf("%%%02X", last)
	}
	return s
}

func decodeComponent(c string) string {
	var b strings.Builder
	for i := 0; i < len(c); i++ {
		if c[i] == '%' && i+2 < len(c) && isHex(c[i+1]) && isHex(c[i+2]) {
			b.WriteByte(unhex(c[i+1])<<4 | unhex(c[i+2]))
			i += 2
			continue
		}
		b.WriteByte(c[i])
	}
	return b.String()
}

func isHex(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

func unhex(c byte) byte {
	switch {
	case '0' <= c && c <= '9':
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// EncodeBranch turns a branch name into a relative path, without extension.
func EncodeBranch(branch string) string {
	parts := strings.Split(branch, "/")
	for i, p := range parts {
		parts[i] = encodeComponent(p)
	}
	return filepath.Join(parts...)
}

// DecodeBranch is the reverse.
func DecodeBranch(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		parts[i] = decodeComponent(p)
	}
	return strings.Join(parts, "/")
}
