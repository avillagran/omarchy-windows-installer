package host

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unsafe"

	"omarchy-windows-installer/internal/efi"
)

const omarchyEntry = "Omarchy Boot"

// rawDisk reads a whole disk. Its buffer has to be aligned, so it copies.
type rawDisk struct{ *os.File }

func (d rawDisk) ReadAt(b []byte, at int64) (int, error) {
	page := make([]byte, len(b)+4096)
	skip := int(-uintptr(unsafe.Pointer(&page[0])) & 4095)
	n, err := d.File.ReadAt(page[skip:skip+len(b)], at)
	return copy(b, page[skip:skip+n]), err
}

// FindOmarchy looks for an installed Omarchy. It changes nothing.
func FindOmarchy(r Report) (*Installed, error) {
	disk, err := os.Open(fmt.Sprintf(`\\.\PhysicalDrive%d`, r.Disk.Number))
	if err != nil {
		return nil, err
	}
	defer disk.Close()
	table, err := readGPT(rawDisk{disk}, r.Disk.Sector)
	if err != nil {
		return nil, err
	}
	j, err := Pending()
	if err != nil {
		return nil, err
	}
	setup := ""
	if j != nil {
		setup = j.StagingGUID
	}
	return findOmarchy(table, r, setup), nil
}

// Remove deletes the installed Omarchy and gives its space to C:. Windows is
// made the first thing to start before anything is deleted. The removal is
// recorded, and each part can be done again, so running it again finishes an
// interrupted one.
func Remove(ctx context.Context, step Step) error {
	at := func(done float64) { step("remove", done) }
	at(0)
	r, err := Inspect(ctx)
	if err != nil {
		return err
	}
	found, err := FindOmarchy(r)
	if err != nil {
		return err
	}
	if r.ESP == nil || !guid.MatchString(r.C.GUID) {
		return errors.New("this Windows can't take the space back")
	}
	var record removal
	if Removing(r, found) {
		if _, err := load(removalPath(), &record); err != nil {
			return err
		}
	} else if found == nil {
		return errors.New("no Omarchy was found next to this Windows")
	} else {
		record = removal{Disk: r.Disk.Number, WindowsGUID: r.C.GUID, End: found.End}
		for _, p := range found.Parts {
			record.Parts = append(record.Parts, p.GUID)
		}
	}
	at(0.3)
	if err := forgetOmarchy(); err != nil {
		return err
	}
	esp, err := volumePath(ctx, r.Disk.Number, r.ESP.GUID)
	if err != nil {
		return err
	}
	if err := cleanESP(esp); err != nil {
		return err
	}
	at(0.4)
	if err := save(removalPath(), record); err != nil {
		return err
	}
	var parts []Partition
	if found != nil {
		parts = found.Parts
	}
	slices.SortFunc(parts, func(a, b Partition) int { return int((b.Start - a.Start) >> 20) }) // the system first
	for i, p := range parts {
		if _, err := powershell(ctx, fmt.Sprintf(`
$p = Get-Partition -DiskNumber %d | Where-Object Guid -eq '%s'
if (-not $p -or $p.Offset -ne %d -or $p.Size -ne %d) { throw 'The disk changed meanwhile; nothing more was deleted.' }
$p | Remove-Partition -Confirm:$false`, r.Disk.Number, p.GUID, p.Start, p.Size)); err != nil {
			return fmt.Errorf("deleting Omarchy: %w", err)
		}
		at(0.4 + 0.3*float64(i+1)/float64(len(parts)))
	}
	if err := Undo(ctx); err != nil { // the installer's own partition, if it is still there
		return err
	}
	at(0.85)
	if _, err := powershell(ctx, fmt.Sprintf(`
$c = Get-Partition -DiskNumber %d | Where-Object Guid -eq '%s'
$size = [Math]::Min([long]($c | Get-PartitionSupportedSize).SizeMax, [long]%d - [long]$c.Offset)
if ($size -gt $c.Size) { $c | Resize-Partition -Size $size }`, r.Disk.Number, r.C.GUID, record.End)); err != nil {
		return fmt.Errorf("giving the space back to Windows: %w", err)
	}
	if err := os.Remove(removalPath()); err != nil {
		return err
	}
	at(1)
	return nil
}

// forgetOmarchy takes Omarchy out of the firmware's start list, once it is
// sure that Windows is in it.
func forgetOmarchy() error {
	if err := allowFirmware(); err != nil {
		return err
	}
	order, err := read("BootOrder")
	if err != nil {
		return err
	}
	var keep []byte
	var ours []string
	windowsStarts := false
	for ; len(order) >= 2; order = order[2:] {
		name := fmt.Sprintf("Boot%04X", binary.LittleEndian.Uint16(order))
		option, err := read(name)
		if err != nil {
			return err
		}
		if option != nil && efi.Description(option) == omarchyEntry {
			ours = append(ours, name)
			continue
		}
		windowsStarts = windowsStarts || bytes.Contains(upper(option), upper(efi.Wide(`\EFI\Microsoft\Boot\bootmgfw.efi`)))
		keep = append(keep, order[:2]...)
	}
	if len(ours) == 0 {
		return nil
	}
	if !windowsStarts {
		return errors.New("Windows is not in this PC's start list, so Omarchy was left in place")
	}
	if err := write("BootOrder", keep); err != nil {
		return err
	}
	for _, name := range ours {
		if err := write(name, nil); err != nil {
			return err
		}
	}
	return nil
}

// upper ignores case in the plain letters of firmware paths, which vary by maker.
func upper(b []byte) []byte {
	out := bytes.Clone(b)
	for i, c := range out {
		if c >= 'a' && c <= 'z' {
			out[i] = c - 32
		}
	}
	return out
}

// cleanESP removes Omarchy's start menu from the partition it shares with Windows.
func cleanESP(esp string) error {
	drop := func(name string) error {
		if err := os.Remove(esp + name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	config, err := os.ReadFile(esp + `loader\loader.conf`)
	if errors.Is(err, os.ErrNotExist) || err == nil && !strings.Contains(string(config), "omarchy") {
		return nil // no start menu, or someone else's
	}
	if err != nil {
		return err
	}
	// The fallback starter belongs to Windows; put its copy back if Omarchy took it.
	fallback := esp + `EFI\Boot\bootx64.efi`
	if data, err := os.ReadFile(fallback); err == nil && bytes.Contains(data, []byte("LoaderInfo: systemd-boot")) {
		starter, err := os.ReadFile(esp + `EFI\Microsoft\Boot\bootmgfw.efi`)
		if err != nil {
			return err
		}
		if err := writeFile(fallback, starter); err != nil {
			return err
		}
	}
	for _, name := range []string{`EFI\systemd\systemd-bootx64.efi`, `loader\random-seed`, `loader\loader.conf`} {
		if err := drop(name); err != nil {
			return err
		}
	}
	for _, folder := range []string{`EFI\systemd`, `loader\entries`, `loader\keys`, `loader`} { // only if empty
		os.Remove(esp + folder)
	}
	return nil
}
