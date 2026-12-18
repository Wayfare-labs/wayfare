package asset

import (
	"encoding/base32"
	"encoding/binary"
)

// ValidCode reports whether code is a valid Stellar asset code: 1 to 12
// ASCII letters or digits. Horizon's credit_alphanum4 and credit_alphanum12
// asset types both use this alphabet; a longer or empty code cannot be
// represented as either.
func ValidCode(code string) bool {
	if len(code) < 1 || len(code) > 12 {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

// ValidAccountID reports whether s is a valid Stellar ed25519 account ID in
// StrKey form: "G" followed by 55 base32 characters, encoding a version byte,
// 32-byte public key, and little-endian CRC16-XModem checksum. The check is
// local so validation adds no dependency.
func ValidAccountID(s string) bool {
	if len(s) != 56 || s[0] != 'G' {
		return false
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil || len(raw) != 35 {
		return false
	}
	// StrKey version byte for an ed25519 public key (account ID) is 6 << 3.
	if raw[0] != 6<<3 {
		return false
	}
	want := binary.LittleEndian.Uint16(raw[33:])
	return crc16XModem(raw[:33]) == want
}

// crc16XModem computes the CRC16-XModem checksum used by Stellar StrKey.
func crc16XModem(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
