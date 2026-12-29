package host

import (
	"encoding/binary"
	"os"
	"slices"
	"testing"
	"unicode/utf16"
)

func withOmarchy() ([]gptEntry, Report) {
	var r Report
	r.C.Start, r.C.Size = 100, 900
	r.Partitions = []Partition{{Start: 0, Size: 100, GUID: "esp"}, {Start: 100, Size: 900, GUID: "c"}, {Start: 1000, Size: 70, GUID: "setup"},
		{Start: 1070, Size: 20, GUID: "boot"}, {Start: 1090, Size: 500, GUID: "root"}, {Start: 1590, Size: 50, GUID: "recovery"}}
	return []gptEntry{{"EFI system partition", 0, 100}, {"Basic data partition", 100, 1000}, {"", 1000, 1070}, {omarchyBoot, 1070, 1090}, {omarchyRoot, 1090, 1590}, {"", 1590, 1640}}, r
}

func TestFindOmarchy(t *testing.T) {
	table, r := withOmarchy()
	got := findOmarchy(table, r, "setup")
	if got == nil || len(got.Parts) != 2 || got.Size != 520 || got.End != 1590 || got.Parts[0].GUID != "boot" || got.Parts[1].GUID != "root" {
		t.Fatalf("got %+v", got)
	}
	// An interrupted removal has deleted the system and left the boot partition.
	table, r.Partitions = slices.Delete(table, 4, 5), slices.Delete(r.Partitions, 4, 5)
	if got := findOmarchy(table, r, "setup"); got == nil || len(got.Parts) != 1 || got.Parts[0].GUID != "boot" {
		t.Fatalf("got %+v", got)
	}
}

func TestFindOmarchyLeavesTheRestAlone(t *testing.T) {
	for name, change := range map[string]func([]gptEntry, *Report) string{
		"a part lost its name": func(e []gptEntry, _ *Report) string { e[3].Name = ""; return "setup" },
		"no names":             func(e []gptEntry, _ *Report) string { e[3].Name, e[4].Name = "linux", "boot"; return "setup" },
		"two installs":         func(e []gptEntry, _ *Report) string { e[5].Name = omarchyRoot; return "setup" },
		"something between":    func([]gptEntry, *Report) string { return "" },
		"Windows disagrees":    func(_ []gptEntry, r *Report) string { r.Partitions[4].Size = 400; return "setup" },
		"it comes before C:":   func(_ []gptEntry, r *Report) string { r.C.Start, r.C.Size = 1590, 50; return "setup" },
	} {
		table, r := withOmarchy()
		setup := change(table, &r)
		if got := findOmarchy(table, r, setup); got != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

type fakeDisk []byte

func (d fakeDisk) ReadAt(b []byte, at int64) (int, error) { return copy(b, d[at:]), nil }

func TestReadGPT(t *testing.T) {
	d := make(fakeDisk, 1<<20)
	copy(d[512:], "EFI PART")
	binary.LittleEndian.PutUint64(d[512+72:], 2)
	binary.LittleEndian.PutUint32(d[512+80:], 128)
	binary.LittleEndian.PutUint32(d[512+84:], 128)
	e := d[1024+128:]
	e[0] = 1
	binary.LittleEndian.PutUint64(e[32:], 2048)
	binary.LittleEndian.PutUint64(e[40:], 4095)
	for i, c := range utf16.Encode([]rune(omarchyRoot)) {
		binary.LittleEndian.PutUint16(e[56+2*i:], c)
	}
	got, err := readGPT(d, 512)
	if err != nil || len(got) != 1 || got[0] != (gptEntry{omarchyRoot, 2048 * 512, 4096 * 512}) {
		t.Fatal(got, err)
	}
	if _, err := readGPT(make(fakeDisk, 1<<20), 512); err == nil {
		t.Error("an empty disk has no partition table")
	}
}

// With OMARCHY_DISK set, reads the table of a real disk or image.
func TestRealDisk(t *testing.T) {
	path := os.Getenv("OMARCHY_DISK")
	if path == "" {
		t.Skip("OMARCHY_DISK is not set")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	list, err := readGPT(f, 512)
	t.Log(list, err)
}
