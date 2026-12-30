package host

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tail counts the clusters in use on C: from this byte to its end.
func tail(from int64) (int64, error) {
	name, _ := windows.UTF16PtrFromString(`\\.\` + os.Getenv("SystemDrive"))
	volume, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(volume)
	var perCluster, perSector, free, total uint32
	root, _ := windows.UTF16PtrFromString(os.Getenv("SystemDrive") + `\`)
	ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDiskFreeSpaceW").Call(uintptr(unsafe.Pointer(root)),
		uintptr(unsafe.Pointer(&perCluster)), uintptr(unsafe.Pointer(&perSector)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)))
	if ok == 0 {
		return 0, err
	}
	next, used := from/int64(perCluster*perSector), int64(0)
	buffer := make([]byte, 16+1<<20) // starting cluster, clusters left, one bit each
	for {
		var n uint32
		const getVolumeBitmap = 0x9006f
		err := windows.DeviceIoControl(volume, getVolumeBitmap, (*byte)(unsafe.Pointer(&next)), 8, &buffer[0], uint32(len(buffer)), &n, nil)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			return 0, err
		}
		for _, b := range buffer[16:n] {
			used += int64(bits.OnesCount8(b))
		}
		if err == nil {
			return used, nil
		}
		next = int64(binary.LittleEndian.Uint64(buffer)) + int64(n-16)*8
	}
}

// watchShrink reports how much of the space C: gives up is already clear.
// Windows moves the files out of it first and says nothing about how far it is.
func watchShrink(size int64, step Step) (stop func()) {
	quit, ended := make(chan struct{}), make(chan struct{})
	step("shrink", 0)
	first, err := tail(size)
	go func() {
		defer close(ended)
		best := 0.0
		for err == nil && first > 0 {
			select {
			case <-quit:
				return
			case <-time.After(400 * time.Millisecond):
			}
			left, problem := tail(size)
			if problem != nil { // the volume is briefly locked while it changes size
				continue
			}
			best = max(best, min(0.99, 1-float64(left)/float64(first)))
			step("shrink", best)
		}
	}()
	return func() { close(quit); <-ended }
}
