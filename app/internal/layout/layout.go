// Package layout decides where everything goes on the disk. It is pure
// arithmetic, so the part that could cost someone their data is testable
// without a disk.
package layout

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

const (
	MiB = int64(1) << 20
	GiB = int64(1) << 30

	// The Omarchy installer refuses less than 32 GiB, 2 GiB of it boot.
	MinOmarchy = 40 * GiB
	// Windows keeps at least this much free space for its own updates.
	KeepFree = 20 * GiB
	bootSize = 2 * GiB
)

// Disk is what Windows reports about the partition being shrunk.
type Disk struct {
	WindowsStart int64 // offset of C:
	WindowsSize  int64
	WindowsFree  int64 // free bytes in the C: file system
	WindowsMin   int64 // the smallest size Windows says it can shrink C: to
	NextStart    int64 // start of the partition after C:, or the end of the disk
}

// Plan is the layout, in disk order: Windows, staging, Omarchy. Staging sits
// against Windows so that C: can grow back over it once Omarchy is installed.
type Plan struct {
	WindowsSize  int64 `json:"windowsSize"`
	StagingStart int64 `json:"stagingStart"`
	StagingSize  int64 `json:"stagingSize"`
	OmarchyStart int64 `json:"omarchyStart"`
	OmarchyEnd   int64 `json:"omarchyEnd"`
}

func up(n int64) int64   { return (n + MiB - 1) / MiB * MiB }
func down(n int64) int64 { return n / MiB * MiB }

// StagingSize is the room the ISO needs on its own NTFS partition.
func StagingSize(iso int64) int64 { return up(iso + 512*MiB) }

// MaxOmarchy is the most that can be given to Omarchy.
func MaxOmarchy(d Disk, staging int64) int64 {
	end := down(d.NextStart)
	floor := max(d.WindowsMin, d.WindowsSize-d.WindowsFree+KeepFree)
	return max(0, down(end-up(d.WindowsStart+floor)-staging))
}

// Offer is the most to offer someone before the download has finished: the
// part of the ISO still to come lands on C: first, and Windows itself uses a
// little more or less from one minute to the next.
func Offer(d Disk, staging, toDownload int64) int64 {
	d.WindowsFree -= toDownload
	d.WindowsMin += toDownload
	return max(0, MaxOmarchy(d, staging)-2*GiB)
}

// Make lays out omarchy bytes for Omarchy. It never plans anything outside
// the space between the start of C: and the next partition.
func Make(d Disk, omarchy, staging int64) (Plan, error) {
	if d.WindowsStart <= 0 || d.WindowsSize <= 0 || d.NextStart < d.WindowsStart+d.WindowsSize {
		return Plan{}, errors.New("the Windows partition does not make sense")
	}
	if omarchy < MinOmarchy {
		return Plan{}, fmt.Errorf("Omarchy needs at least %d GiB", MinOmarchy/GiB)
	}
	if limit := MaxOmarchy(d, staging); omarchy > limit {
		return Plan{}, fmt.Errorf("only %d GiB can be freed for Omarchy", limit/GiB)
	}
	p := Plan{StagingSize: up(staging), OmarchyEnd: down(d.NextStart)}
	p.OmarchyStart = down(p.OmarchyEnd - omarchy)
	p.StagingStart = p.OmarchyStart - p.StagingSize
	p.WindowsSize = min(d.WindowsSize, p.StagingStart-d.WindowsStart)
	return p, nil
}

var linuxDisk = regexp.MustCompile(`^/dev/(nvme\d+n\d+|sd[a-z]|mmcblk\d+|disk/by-id/[A-Za-z0-9._-]+)$`)

var languageCode = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)

// Credentials holds the password the disk is encrypted with until the first
// start, when Omarchy replaces it with the owner's. It is random and used once.
func Credentials() ([]byte, error) {
	return json.Marshal(map[string]any{"encryption_password": rand.Text() + rand.Text(), "users": []string{}})
}

// Answers writes the Omarchy installer's own configuration file: install into
// exactly the planned free space, and let the owner create their account and
// disk password at the first start, in the given Omarchy language.
func Answers(p Plan, linux, language string) ([]byte, error) {
	if !linuxDisk.MatchString(linux) {
		return nil, fmt.Errorf("unexpected disk name %q", linux)
	}
	if !languageCode.MatchString(language) {
		return nil, fmt.Errorf("unexpected language %q", language)
	}
	type m = map[string]any
	boot := p.OmarchyStart + bootSize
	mirror := func(url string) m { return m{"url": url} }
	return json.MarshalIndent(m{
		"app_config": nil, "archinstall-language": "English", "auth_config": m{},
		"audio_config":      m{"audio": "pipewire"},
		"bootloader_config": m{"bootloader": "Limine", "uki": false, "removable": false},
		"custom_commands":   []string{},
		"omarchy_install": m{
			"input_method": "none", "input_xkb_layout": "", "language": language,
			"mode": "protected", "defer_provisioning": true, "target_mount": "/mnt",
			"boot":    m{"esp_mount": "/boot", "esp_path": "/EFI/limine", "efi_binary": "limine_x64.efi", "enable_fallback": true},
			"storage": m{"esp_device": nil, "root_device": nil, "root_mapper": nil, "luks_uuid": nil, "kernel": "linux-omarchy"},
			"free_space_plan": m{"disk": linux, "needs_mklabel": false,
				"efi_start_b": p.OmarchyStart, "efi_end_b": boot,
				"root_start_b": boot + MiB, "root_end_b": p.OmarchyEnd},
		},
		"disk_config": m{"config_type": "pre_mounted_config", "mountpoint": "/mnt"},
		"hostname":    "omarchy", "kernels": []string{"linux-omarchy"},
		"network_config": m{"type": "iso"}, "ntp": true, "parallel_downloads": 8,
		"script": nil, "services": []string{}, "swap": true, "timezone": "UTC",
		"locale_config": m{"kb_layout": "us", "sys_enc": "UTF-8", "sys_lang": "en_US.UTF-8"},
		"mirror_config": m{"custom_repositories": []string{}, "mirror_regions": m{}, "optional_repositories": []string{},
			"custom_servers": []m{mirror("https://mirror.omarchy.org/$repo/os/$arch"),
				mirror("https://mirror.rackspace.com/archlinux/$repo/os/$arch"),
				mirror("https://geo.mirror.pkgbuild.com/$repo/os/$arch")}},
		"packages":       []string{"base-devel", "git", "omarchy-keyring", "omarchy-settings", "omarchy"},
		"profile_config": m{"gfx_driver": nil, "greeter": nil, "profile": m{}}, "version": "3.0.9",
	}, "", "  ")
}
