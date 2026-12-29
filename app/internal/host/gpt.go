package host

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"unicode/utf16"
)

// Omarchy's installer names its partitions, and Windows does not show those
// names. They are the only thing the removal goes by, so they are read from
// the partition table itself.
const omarchyBoot, omarchyRoot = "OMARCHY_EFI", "OMARCHY_ROOT"

type gptEntry struct {
	Name       string
	Start, End int64 // bytes
}

func readGPT(disk io.ReaderAt, sector int64) ([]gptEntry, error) {
	if sector != 512 && sector != 4096 {
		return nil, errors.New("unknown sector size")
	}
	data := make([]byte, 1<<20) // raw disks are read in whole, aligned blocks
	if _, err := disk.ReadAt(data, 0); err != nil {
		return nil, err
	}
	head := data[sector:]
	if string(head[:8]) != "EFI PART" {
		return nil, errors.New("no partition table")
	}
	first, count, size := int64(binary.LittleEndian.Uint64(head[72:])), int64(binary.LittleEndian.Uint32(head[80:])), int64(binary.LittleEndian.Uint32(head[84:]))
	if first < 2 || size < 128 || size > 4096 || count > 1024 || first*sector+count*size > int64(len(data)) {
		return nil, errors.New("unusual partition table")
	}
	var list []gptEntry
	for i := range count {
		e := data[first*sector+i*size:][:size]
		if bytes.Equal(e[:16], make([]byte, 16)) {
			continue
		}
		name := make([]uint16, 36)
		binary.Read(bytes.NewReader(e[56:128]), binary.LittleEndian, name)
		for n, c := range name {
			if c == 0 {
				name = name[:n]
				break
			}
		}
		list = append(list, gptEntry{Name: string(utf16.Decode(name)),
			Start: int64(binary.LittleEndian.Uint64(e[32:])) * sector, End: (int64(binary.LittleEndian.Uint64(e[40:])) + 1) * sector})
	}
	return list, nil
}

// Installed is an Omarchy next to this Windows that can be removed.
type Installed struct {
	Parts []Partition `json:"-"`
	Size  int64       `json:"size"`
	End   int64       `json:"-"`
}

// findOmarchy matches the named partitions with the ones Windows lists. It
// finds nothing unless every one of them follows C: with only free space or
// the installer's own partition (setup) between, so the space can go back.
func findOmarchy(table []gptEntry, r Report, setup string) *Installed {
	found, seen := &Installed{}, map[string]bool{}
	for _, e := range table {
		if e.Name != omarchyBoot && e.Name != omarchyRoot {
			continue
		}
		if seen[e.Name] { // two installs: not ours to choose
			return nil
		}
		seen[e.Name] = true
		for _, p := range r.Partitions {
			if p.Start == e.Start && p.Start+p.Size == e.End && p.GUID != "" {
				found.Parts = append(found.Parts, p)
				found.Size += p.Size
				found.End = max(found.End, e.End)
			}
		}
	}
	if len(found.Parts) == 0 || len(found.Parts) != len(seen) {
		return nil
	}
	for _, p := range r.Partitions {
		ours := p.GUID == setup && setup != ""
		for _, o := range found.Parts {
			ours = ours || p.GUID == o.GUID
		}
		if !ours && p.Start >= r.C.Start+r.C.Size && p.Start < found.End {
			return nil
		}
	}
	for _, o := range found.Parts {
		if o.Start < r.C.Start+r.C.Size {
			return nil
		}
	}
	return found
}
