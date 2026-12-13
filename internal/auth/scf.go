package auth

// scfIndexes is the fixed index list used by the client's getSCF() anti-tamper
// routine. The value it produces is sent alongside the encrypted token; the
// server rejects requests whose value does not match the token.
// Matches getSCF() observed on 2026-12-13 in
// https://access.dwservice.net/app/packages/dws/access/32/main.js.
var scfIndexes = []int{86, 17, 4, 23, 15, 18, 13, 9, 7, 21, 71, 35, 8, 31, 6, 11, 5, 2, 12, 26, 9, 24, 4}

// scfFieldName is the (obfuscated) form field carrying the checksum.
const scfFieldName = "c5d6uQN2TRf1tYB25Y24"

// scf computes the anti-tamper checksum for a token JSON string, matching the
// browser client's getSCF(): concatenate token[i % len(token)] for each fixed
// index i.
func scf(token string) string {
	l := len(token)
	if l == 0 {
		return ""
	}
	b := make([]byte, len(scfIndexes))
	for i, idx := range scfIndexes {
		b[i] = token[idx%l]
	}
	return string(b)
}
