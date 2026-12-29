package host

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// isoFile reads one small file out of an ISO 9660 image with Rock Ridge names.
func isoFile(image io.ReaderAt, path string) ([]byte, error) {
	const sector, most = 2048, 1 << 20
	head := make([]byte, sector)
	if _, err := image.ReadAt(head, 16*sector); err != nil {
		return nil, err
	}
	if string(head[1:6]) != "CD001" {
		return nil, fmt.Errorf("not an ISO 9660 image")
	}
	read := func(record []byte) ([]byte, error) {
		size := binary.LittleEndian.Uint32(record[10:])
		if size > most {
			return nil, fmt.Errorf("%s is too large", path)
		}
		data := make([]byte, size)
		_, err := image.ReadAt(data, int64(binary.LittleEndian.Uint32(record[2:]))*sector)
		return data, err
	}
	data, err := read(head[156:190])
	for _, name := range strings.Split(path, "/") {
		if err != nil {
			return nil, err
		}
		var found []byte
		for at := 0; at < len(data); {
			size := int(data[at])
			if size == 0 { // records do not cross sectors
				at = (at/sector + 1) * sector
				continue
			}
			if size < 34 || at+size > len(data) {
				return nil, fmt.Errorf("the image has a damaged folder")
			}
			record := data[at : at+size]
			// NM: signature, length, version, flags, name
			if i := bytes.Index(record[33:], []byte("NM")); i >= 0 {
				if nm := record[33+i:]; len(nm) > 5 && int(nm[2]) <= len(nm) && nm[2] >= 5 && string(nm[5:nm[2]]) == name {
					found = record
					break
				}
			}
			at += size
		}
		if found == nil {
			return nil, fmt.Errorf("the image has no %s", path)
		}
		data, err = read(found)
	}
	return data, err
}
