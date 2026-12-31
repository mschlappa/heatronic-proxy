// Package ht implements the Heatronic telegram checksum.
package ht

// Checksum returns the HT checksum of a telegram before its CRC and delimiter.
func Checksum(b []byte) byte {
	var c byte
	for _, v := range b {
		high := c&128 != 0
		c = c<<1 ^ v
		if high {
			c ^= 0x19
		}
	}
	return c
}
