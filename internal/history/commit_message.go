package history

import (
	"bytes"
	"unicode/utf8"
)

// ValidCommitMessage preserves the canonical metadata grammar used by
// Store and Wire. Context is separate and need not be nonblank.
func ValidCommitMessage(message []byte) bool {
	if len(message) > 4096 || !utf8.Valid(message) || bytes.IndexByte(message, 0) >= 0 {
		return false
	}
	for _, r := range string(message) {
		if !commitWhiteSpace(r) {
			return true
		}
	}
	return false
}

func commitWhiteSpace(r rune) bool {
	return r >= 9 && r <= 13 || r == 0x20 || r == 0x85 || r == 0xa0 || r == 0x1680 || r >= 0x2000 && r <= 0x200a || r == 0x2028 || r == 0x2029 || r == 0x202f || r == 0x205f || r == 0x3000
}
