// Package host reads and changes the Windows PC. Everything that decides is
// here and portable; everything that touches the machine is in *_windows.go.
package host

import (
	"fmt"
	"strings"

	"omarchy-windows-installer/internal/layout"
)

// Partition is one entry of the partition table.
type Partition struct {
	Number int    `json:"number"`
	Start  int64  `json:"start"`
	Size   int64  `json:"size"`
	Type   string `json:"type"`
	GUID   string `json:"guid"`
}

// Report is what inspect.ps1 prints.
type Report struct {
	Model      string `json:"model"`
	Memory     int64  `json:"memory"`
	Windows    string `json:"windows"`
	Build      int    `json:"build"`
	Arch       string `json:"arch"`
	SecureBoot bool   `json:"secureBoot"`
	UEFI       bool   `json:"uefi"`
	Disk       struct {
		Number        int    `json:"number"`
		Name          string `json:"name"`
		Size          int64  `json:"size"`
		Bus           string `json:"bus"`
		Style         string `json:"style"`
		Sector        int64  `json:"sector"`
		InternalDisks int    `json:"internalDisks"`
		USBDisks      int    `json:"usbDisks"`
		UniqueID      string `json:"uniqueId"`
		Dynamic       bool   `json:"dynamic"`
	} `json:"disk"`
	C struct {
		Number int    `json:"number"`
		Start  int64  `json:"start"`
		Size   int64  `json:"size"`
		Free   int64  `json:"free"`
		Min    int64  `json:"min"`
		Next   int64  `json:"next"`
		GUID   string `json:"guid"`
		FS     string `json:"fs"`
	} `json:"c"`
	ESP       *Partition `json:"esp"`
	BitLocker struct {
		Status  int `json:"status"`
		Percent int `json:"percent"`
	} `json:"bitlocker"`
	Battery     int  `json:"battery"`
	Online      bool `json:"online"`
	Controllers []struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	} `json:"controllers"`
	Partitions []Partition `json:"partitions"`
}

// Space is the shrink arithmetic's view of the report.
func (r Report) Space() layout.Disk {
	return layout.Disk{WindowsStart: r.C.Start, WindowsSize: r.C.Size, WindowsFree: r.C.Free, WindowsMin: r.C.Min, NextStart: r.C.Next}
}

// Intel VMD controllers, whose NVMe drives Linux's vmd driver exposes. Other
// Intel RAID modes hide the drive from Linux altogether.
var vmd = []string{"DEV_201D", "DEV_28C0", "DEV_467F", "DEV_4C3D", "DEV_7D0B", "DEV_9A0B", "DEV_A77F", "DEV_AD0B", "DEV_B06F", "DEV_B60B"}

// LinuxDisk is the name the drive will have in the Omarchy installer, or ""
// if that can't be known for certain.
func (r Report) LinuxDisk() string {
	if r.Disk.InternalDisks != 1 {
		return ""
	}
	switch r.Disk.Bus {
	case "NVMe":
		return "/dev/nvme0n1"
	case "SATA", "ATA":
		return "/dev/sda"
	case "RAID":
		for _, c := range r.Controllers {
			for _, id := range vmd {
				if strings.Contains(strings.ToUpper(c.ID), "VEN_8086&"+id) {
					return "/dev/nvme0n1"
				}
			}
		}
	}
	return ""
}

// Blocker is one reason Omarchy can't be installed yet, by code; the page has
// the words for each.
type Blocker string

const (
	NotX64       Blocker = "arch"
	NotUEFI      Blocker = "uefi"
	DynamicDisk  Blocker = "dynamic"
	ManyDisks    Blocker = "disks"
	RAIDMode     Blocker = "raid"
	NoESP        Blocker = "esp"
	LittleMemory Blocker = "memory"
	NoSpace      Blocker = "space"
	OnBattery    Blocker = "battery"
	USBDrive     Blocker = "usb"
)

// Stopped is the error for a PC that something stands in the way of.
type Stopped struct{ By []Blocker }

func (s Stopped) Error() string { return fmt.Sprintf("this PC is not ready: %v", s.By) }

// usbInTheWay tells whether Linux could name a USB drive /dev/sda in place of
// the internal disk. NVMe drives have names of their own.
func (r Report) usbInTheWay() bool { return r.LinuxDisk() == "/dev/sda" && r.Disk.USBDisks > 0 }

// Blockers lists what stands in the way. BitLocker and Secure Boot are not
// among them: Unlock turns the first off, and Restart leads to the second.
func (r Report) Blockers(staging int64) []Blocker {
	list := []Blocker{}
	add := func(when bool, b Blocker) {
		if when {
			list = append(list, b)
		}
	}
	add(r.Arch != "9", NotX64)
	add(!r.UEFI || r.Disk.Style != "GPT", NotUEFI)
	add(r.Disk.Dynamic, DynamicDisk)
	add(r.Disk.InternalDisks > 1, ManyDisks)
	add(r.Disk.InternalDisks <= 1 && r.LinuxDisk() == "", RAIDMode)
	add(r.ESP == nil, NoESP)
	add(r.Memory < 7*layout.GiB/2, LittleMemory)
	add(layout.MaxOmarchy(r.Space(), staging) < layout.MinOmarchy, NoSpace)
	add(r.usbInTheWay(), USBDrive)
	add(!r.Online && r.Battery >= 0 && r.Battery < 50, OnBattery)
	return list
}

// Empty reports whether nothing but free space lies between start and end.
func Empty(parts []Partition, start, end int64) bool {
	for _, p := range parts {
		if p.Start < end && start < p.Start+p.Size {
			return false
		}
	}
	return true
}
