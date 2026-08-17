package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
)

// hash renders a credential as the value the index stores and matches on.
//
// A plain SHA-256, not a password hash, and that is the contract's requirement
// rather than a shortcut: a device token is "matched by looking that hash up
// rather than by comparing candidates", and a per-row salt would make the lookup
// a scan over every device. What a salt buys — cost against a dictionary — buys
// little here either, because nothing that reaches this function is a password.
// Tokens and device codes carry 130 bits from a cryptographic source and are not
// enumerable at all.
//
// The user code is the one exception worth stating: forty bits, which is
// enumerable offline by anyone who has the index. It is accepted because such an
// attacker has already read every device's token hash and the library itself,
// and because the code they would recover expires in minutes and is single-use.
//
// Hex rather than raw bytes because the column is TEXT and a hex digest sorts,
// indexes and prints without an encoding step anywhere.
func hash(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:])
}

// equal reports whether two credentials match, in time that does not depend on
// how far along they first differ.
//
// Used for the admin token, which is the one credential compared against a value
// this process holds rather than looked up by hash. Both are hashed first, so
// the comparison is always over two 32-byte digests: subtle.ConstantTimeCompare
// returns 0 immediately for inputs of different lengths, which would otherwise
// make the length of the configured token observable from the outside.
func equal(presented, configured string) bool {
	a, b := sha256.Sum256([]byte(presented)), sha256.Sum256([]byte(configured))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}
