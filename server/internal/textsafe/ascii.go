package textsafe

import "unicode/utf8"

// IsASCII reports whether every byte of s is below utf8.RuneSelf — the early
// exit that keeps markForeignScriptLetters from consulting a script table on
// the plain paths almost every walked file has, and the test internal/config
// holds a host name to. The empty string is ASCII: no byte of it is not.
func IsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
