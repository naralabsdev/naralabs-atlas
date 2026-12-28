// Package contractspec extracts SEP-0048 event specifications from a deployed
// Soroban contract's WASM and converts them to Atlas event schema bodies.
//
// The spec is read from the contract itself (the "contractspecv0" custom
// section), so the schema reflects what the contract declares rather than
// what was observed in events.
package contractspec

import (
	"errors"
	"fmt"
)

// SpecSectionName is the WASM custom section that carries SEP-0048 entries.
const SpecSectionName = "contractspecv0"

var wasmMagic = []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}

// CustomSection returns the payload of the first custom section with the given name.
func CustomSection(wasm []byte, name string) ([]byte, error) {
	if len(wasm) < len(wasmMagic) || string(wasm[:len(wasmMagic)]) != string(wasmMagic) {
		return nil, errors.New("not a WASM module (bad magic or version)")
	}
	pos := len(wasmMagic)
	for pos < len(wasm) {
		id := wasm[pos]
		pos++
		size, n, err := readU32LEB(wasm[pos:])
		if err != nil {
			return nil, fmt.Errorf("section size: %w", err)
		}
		pos += n
		end := pos + int(size)
		if end > len(wasm) || end < pos {
			return nil, errors.New("section exceeds module length")
		}
		body := wasm[pos:end]
		pos = end
		if id != 0 {
			continue
		}
		nameLen, m, err := readU32LEB(body)
		if err != nil {
			return nil, fmt.Errorf("custom section name length: %w", err)
		}
		if m+int(nameLen) > len(body) {
			return nil, errors.New("custom section name exceeds section")
		}
		if string(body[m:m+int(nameLen)]) == name {
			return body[m+int(nameLen):], nil
		}
	}
	return nil, fmt.Errorf("custom section %q not found", name)
}

func readU32LEB(b []byte) (uint32, int, error) {
	var result uint32
	var shift uint
	for i := 0; i < len(b) && i < 5; i++ {
		c := b[i]
		result |= uint32(c&0x7f) << shift
		if c&0x80 == 0 {
			return result, i + 1, nil
		}
		shift += 7
	}
	return 0, 0, errors.New("invalid LEB128 u32")
}
