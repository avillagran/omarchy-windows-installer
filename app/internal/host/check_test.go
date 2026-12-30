package host

import (
	"slices"
	"testing"

	"omarchy-windows-installer/internal/layout"
)

func ready() Report {
	var r Report
	r.Arch, r.UEFI, r.Memory, r.Online = "9", true, 16*layout.GiB, true
	r.Disk.Style, r.Disk.Bus, r.Disk.InternalDisks = "GPT", "NVMe", 1
	r.C.Start, r.C.Size, r.C.Free = 277*layout.MiB, 475*layout.GiB, 420*layout.GiB
	r.C.Min, r.C.Next = 60*layout.GiB, 277*layout.MiB+475*layout.GiB
	r.ESP = &Partition{Number: 1}
	return r
}

func TestAReadyPCHasNoBlockers(t *testing.T) {
	if got := ready().Blockers(7 * layout.GiB); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestEachProblemIsNamed(t *testing.T) {
	for want, spoil := range map[Blocker]func(*Report){
		NotX64:       func(r *Report) { r.Arch = "12" },
		NotUEFI:      func(r *Report) { r.Disk.Style = "MBR" },
		DynamicDisk:  func(r *Report) { r.Disk.Dynamic = true },
		ManyDisks:    func(r *Report) { r.Disk.InternalDisks = 2 },
		RAIDMode:     func(r *Report) { r.Disk.Bus = "RAID" },
		NoESP:        func(r *Report) { r.ESP = nil },
		LittleMemory: func(r *Report) { r.Memory = 2 * layout.GiB },
		NoSpace:      func(r *Report) { r.C.Min = r.C.Size },
		OnBattery:    func(r *Report) { r.Online, r.Battery = false, 30 },
		USBDrive:     func(r *Report) { r.Disk.Bus, r.Disk.USBDisks = "SATA", 1 },
	} {
		r := ready()
		spoil(&r)
		if got := r.Blockers(7 * layout.GiB); !slices.Equal(got, []Blocker{want}) {
			t.Errorf("want %s, got %v", want, got)
		}
	}
	r := ready()
	r.SecureBoot, r.BitLocker.Status = true, 1 // the program deals with these itself
	r.Disk.USBDisks = 1                        // an NVMe drive keeps its name
	if got := r.Blockers(7 * layout.GiB); len(got) != 0 {
		t.Error(got)
	}
}

func TestVMDDrivesAreReachableFromLinux(t *testing.T) {
	r := ready()
	r.Disk.Bus = "RAID"
	r.Controllers = append(r.Controllers, struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}{"Intel RST VMD Controller 9A0B", `PCI\VEN_8086&DEV_9A0B&SUBSYS_0A5C1028&REV_00\3&11583659&0&70`})
	if r.LinuxDisk() != "/dev/nvme0n1" {
		t.Fatal(r.LinuxDisk())
	}
}

func TestEmpty(t *testing.T) {
	parts := []Partition{{Start: 0, Size: 10}, {Start: 20, Size: 5}}
	if !Empty(parts, 10, 20) || Empty(parts, 9, 20) || Empty(parts, 10, 21) || Empty(parts, 21, 22) {
		t.Fatal("wrong")
	}
}
