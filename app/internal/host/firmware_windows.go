package host

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"omarchy-windows-installer/internal/efi"
)

const (
	efiGlobal  = "{8be4df61-93ca-11d2-aa0d-00e098032b8c}"
	attributes = 7 // non-volatile, boot service, runtime
	entryName  = "Omarchy Setup"
)

var (
	kernel32    = windows.NewLazySystemDLL("kernel32.dll")
	getVariable = kernel32.NewProc("GetFirmwareEnvironmentVariableW")
	setVariable = kernel32.NewProc("SetFirmwareEnvironmentVariableExW")
)

func allowFirmware() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	var id windows.LUID
	name, _ := windows.UTF16PtrFromString("SeSystemEnvironmentPrivilege")
	if err := windows.LookupPrivilegeValue(nil, name, &id); err != nil {
		return err
	}
	state := windows.Tokenprivileges{PrivilegeCount: 1}
	state.Privileges[0] = windows.LUIDAndAttributes{Luid: id, Attributes: windows.SE_PRIVILEGE_ENABLED}
	return windows.AdjustTokenPrivileges(token, false, &state, 0, nil, nil)
}

// read returns nil when the variable does not exist.
func read(name string) ([]byte, error) {
	n, _ := windows.UTF16PtrFromString(name)
	g, _ := windows.UTF16PtrFromString(efiGlobal)
	b := make([]byte, 4096)
	size, _, err := getVariable.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if size == 0 {
		if errors.Is(err, windows.ERROR_ENVVAR_NOT_FOUND) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return b[:size], nil
}

// write with no data deletes the variable.
func write(name string, data []byte) error {
	n, _ := windows.UTF16PtrFromString(name)
	g, _ := windows.UTF16PtrFromString(efiGlobal)
	var p unsafe.Pointer
	if len(data) > 0 {
		p = unsafe.Pointer(&data[0])
	}
	if ok, _, err := setVariable.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(g)), uintptr(p), uintptr(len(data)), attributes); ok == 0 {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	return nil
}

// addBoot adds an entry for file on the ESP. BootOrder is left alone, so
// Windows stays the default and nothing starts the entry by itself.
func addBoot(esp efi.Partition, file string) (int, error) {
	if err := allowFirmware(); err != nil {
		return -1, err
	}
	option, err := efi.LoadOption(entryName, esp, file)
	if err != nil {
		return -1, err
	}
	slot := -1
	for i := 0; i < 0x200 && slot < 0; i++ {
		have, err := read(fmt.Sprintf("Boot%04X", i))
		if err != nil {
			return -1, err
		}
		if have == nil || efi.Description(have) == entryName {
			slot = i
		}
	}
	if slot < 0 {
		return -1, errors.New("the firmware has no free boot entry")
	}
	name := fmt.Sprintf("Boot%04X", slot)
	if err := write(name, option); err != nil {
		return -1, err
	}
	back, err := read(name)
	if err != nil || efi.Description(back) != entryName {
		return slot, fmt.Errorf("the firmware did not keep the boot entry (%v)", err)
	}
	return slot, nil
}

// startOnce asks the firmware to start an entry at the next boot only, or
// takes that back when slot is negative.
func startOnce(slot int) error {
	if err := allowFirmware(); err != nil {
		return err
	}
	if slot >= 0 {
		return write("BootNext", binary.LittleEndian.AppendUint16(nil, uint16(slot)))
	}
	if next, err := read("BootNext"); err != nil || next == nil {
		return err
	}
	return write("BootNext", nil)
}

// forgetBoot removes the entry addBoot made, if it is still that entry.
func forgetBoot(slot int) error {
	if err := allowFirmware(); err != nil {
		return err
	}
	name := fmt.Sprintf("Boot%04X", slot)
	have, err := read(name)
	if err != nil || have == nil || efi.Description(have) != entryName {
		return err
	}
	if next, _ := read("BootNext"); len(next) == 2 && int(binary.LittleEndian.Uint16(next)) == slot {
		if err := write("BootNext", nil); err != nil {
			return err
		}
	}
	return write(name, nil)
}
