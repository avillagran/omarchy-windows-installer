// Package efi builds the firmware boot entry that starts the installer once.
package efi

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
)

// Partition is the EFI system partition as the firmware names it.
type Partition struct {
	Number     uint32
	StartLBA   uint64
	SizeLBA    uint64
	UniqueGUID string
}

// Wide is text the way firmware stores it: UTF-16 with a zero at the end.
func Wide(s string) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, append(utf16.Encode([]rune(s)), 0))
	return b.Bytes()
}

// guidBytes is the mixed-endian form GPT and UEFI store GUIDs in.
func guidBytes(s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.ReplaceAll(strings.Trim(s, "{}"), "-", ""))
	if err != nil || len(b) != 16 {
		return nil, fmt.Errorf("bad GUID %q", s)
	}
	b[0], b[1], b[2], b[3] = b[3], b[2], b[1], b[0]
	b[4], b[5] = b[5], b[4]
	b[6], b[7] = b[7], b[6]
	return b, nil
}

func node(kind, sub byte, data []byte) []byte {
	n := len(data) + 4
	return append([]byte{kind, sub, byte(n), byte(n >> 8)}, data...)
}

// LoadOption encodes an EFI_LOAD_OPTION for a file on a partition.
func LoadOption(description string, p Partition, file string) ([]byte, error) {
	guid, err := guidBytes(p.UniqueGUID)
	if err != nil {
		return nil, err
	}
	var disk bytes.Buffer
	binary.Write(&disk, binary.LittleEndian, p.Number)
	binary.Write(&disk, binary.LittleEndian, p.StartLBA)
	binary.Write(&disk, binary.LittleEndian, p.SizeLBA)
	disk.Write(guid)
	disk.Write([]byte{2, 2}) // GPT, identified by GUID
	path := append(node(4, 1, disk.Bytes()), node(4, 4, Wide(file))...)
	path = append(path, 0x7f, 0xff, 4, 0)

	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, uint32(1)) // active
	binary.Write(&out, binary.LittleEndian, uint16(len(path)))
	out.Write(Wide(description))
	out.Write(path)
	return out.Bytes(), nil
}

// Description reads the name back out of a load option.
func Description(option []byte) string {
	var name []uint16
	for i := 6; i+1 < len(option); i += 2 {
		c := binary.LittleEndian.Uint16(option[i:])
		if c == 0 {
			break
		}
		name = append(name, c)
	}
	return string(utf16.Decode(name))
}
