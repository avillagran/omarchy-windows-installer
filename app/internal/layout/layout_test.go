package layout

import (
	"encoding/json"
	"testing"
)

// A 512 GB drive as Windows partitions it: ESP, MSR, C:, recovery.
func laptop() Disk {
	return Disk{WindowsStart: 277 * MiB, WindowsSize: 475 * GiB, WindowsFree: 420 * GiB,
		WindowsMin: 60 * GiB, NextStart: 277*MiB + 475*GiB}
}

func TestEverythingStaysBetweenWindowsAndTheNextPartition(t *testing.T) {
	d, staging := laptop(), StagingSize(6451640320)
	limit := MaxOmarchy(d, staging)
	for omarchy := MinOmarchy; omarchy <= limit; omarchy += 7*GiB + 12345 {
		p, err := Make(d, omarchy, staging)
		if err != nil {
			t.Fatal(err)
		}
		if p.WindowsSize < d.WindowsMin || p.WindowsSize < d.WindowsSize-d.WindowsFree+KeepFree {
			t.Fatalf("Windows shrunk too far: %+v", p)
		}
		if d.WindowsStart+p.WindowsSize > p.StagingStart || p.StagingStart+p.StagingSize > p.OmarchyStart ||
			p.OmarchyStart+omarchy > p.OmarchyEnd+MiB || p.OmarchyEnd > d.NextStart {
			t.Fatalf("overlap: %+v", p)
		}
		for _, n := range []int64{p.StagingStart, p.StagingSize, p.OmarchyStart, p.OmarchyEnd} {
			if n%MiB != 0 {
				t.Fatalf("unaligned: %+v", p)
			}
		}
	}
}

func TestSpaceAlreadyFreeIsUsedBeforeShrinking(t *testing.T) {
	d := laptop()
	d.WindowsSize = 300 * GiB
	d.WindowsFree = 250 * GiB
	p, err := Make(d, 100*GiB, 7*GiB)
	if err != nil || p.WindowsSize != d.WindowsSize {
		t.Fatalf("shrank Windows without need: %+v %v", p, err)
	}
}

func TestRefusesWhatDoesNotFit(t *testing.T) {
	d, staging := laptop(), 7*GiB
	if _, err := Make(d, MinOmarchy-1, staging); err == nil {
		t.Fatal("accepted too little space")
	}
	if _, err := Make(d, MaxOmarchy(d, staging)+MiB, staging); err == nil {
		t.Fatal("accepted more than there is")
	}
	d.WindowsMin = d.WindowsSize
	if MaxOmarchy(d, staging) != 0 {
		t.Fatal("offered space Windows can't free")
	}
	d.NextStart = d.WindowsStart + 1
	if _, err := Make(d, MinOmarchy, staging); err == nil {
		t.Fatal("accepted an impossible disk")
	}
}

func TestAnswersNameThePlannedRangeAndHoldNoSecret(t *testing.T) {
	p, _ := Make(laptop(), 100*GiB, 7*GiB)
	raw, err := Answers(p, "/dev/nvme0n1", "pt-BR")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Install struct {
			Defer    bool `json:"defer_provisioning"`
			Language string
			Plan     struct {
				Disk      string
				Label     bool  `json:"needs_mklabel"`
				EfiStart  int64 `json:"efi_start_b"`
				EfiEnd    int64 `json:"efi_end_b"`
				RootStart int64 `json:"root_start_b"`
				RootEnd   int64 `json:"root_end_b"`
			} `json:"free_space_plan"`
		} `json:"omarchy_install"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	f := got.Install.Plan
	if !got.Install.Defer || got.Install.Language != "pt-BR" || f.Label || f.EfiStart != p.OmarchyStart || f.RootEnd != p.OmarchyEnd || f.EfiEnd >= f.RootStart {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"", "/dev/nvme0n1p3", "/dev/sda1", "/dev/disk/by-id/../sda"} {
		if _, err := Answers(p, bad, "en"); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// The XPS 13 this was found on: 104 GiB offered, 97 possible once downloaded.
func TestAnOfferStillFitsAfterTheDownload(t *testing.T) {
	iso := int64(6451640320)
	d := Disk{WindowsStart: 537919488, WindowsSize: 226574204928, WindowsFree: 140636172288, WindowsMin: 85990555648, NextStart: 227112124416}
	offer := Offer(d, StagingSize(iso), iso)
	d.WindowsFree -= iso + GiB
	d.WindowsMin += iso + GiB
	if _, err := Make(d, offer, StagingSize(iso)); err != nil || offer < 90*GiB {
		t.Fatal(offer/GiB, err)
	}
}
