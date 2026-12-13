// Package ids generates sortable ULIDs without external dependencies.
package ids

import (
	"crypto/rand"
	"fmt"
	"time"
)

const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// ULID returns a 26-character Crockford Base32 ULID: 48 bits of UTC
// milliseconds followed by 80 bits of randomness.
func ULID() string {
	var entropy [10]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		panic(fmt.Sprintf("read entropy: %v", err))
	}
	ms := uint64(time.Now().UTC().UnixMilli()) & 0xffffffffffff
	var out [26]byte

	// First 10 characters encode the 48-bit timestamp.
	for i := 9; i >= 0; i-- {
		out[i] = alphabet[ms&31]
		ms >>= 5
	}

	// Remaining 16 characters encode the 80 entropy bits in stream order.
	for i := 10; i < 26; i++ {
		bitIndex := (i - 10) * 5
		byteIndex := bitIndex / 8
		offset := bitIndex % 8
		window := uint16(entropy[byteIndex]) << 8
		if byteIndex+1 < len(entropy) {
			window |= uint16(entropy[byteIndex+1])
		}
		out[i] = alphabet[(window>>(11-offset))&31]
	}
	return string(out[:])
}
