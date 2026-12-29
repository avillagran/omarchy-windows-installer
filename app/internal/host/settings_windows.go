package host

import "encoding/binary"

// openSettings is the UEFI bit that asks the firmware to open its settings at
// the next start (EFI_OS_INDICATIONS_BOOT_TO_FW_UI).
const openSettings = 1

// CanOpenSettings tells whether the firmware takes that request.
func CanOpenSettings() bool {
	if allowFirmware() != nil {
		return false
	}
	raw, err := read("OsIndicationsSupported")
	return err == nil && len(raw) == 8 && binary.LittleEndian.Uint64(raw)&openSettings != 0
}

// requestSettings sets the bit directly. "shutdown /fw" does the same, but
// fails with error 203 on PCs where the variable does not exist yet.
func requestSettings() error {
	if err := allowFirmware(); err != nil {
		return err
	}
	raw, err := read("OsIndications")
	if err != nil {
		return err
	}
	var now uint64
	if len(raw) == 8 {
		now = binary.LittleEndian.Uint64(raw)
	}
	return write("OsIndications", binary.LittleEndian.AppendUint64(nil, now|openSettings))
}
