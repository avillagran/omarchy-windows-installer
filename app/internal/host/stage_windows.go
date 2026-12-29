package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"omarchy-windows-installer/internal/efi"
	"omarchy-windows-installer/internal/layout"
	"omarchy-windows-installer/internal/release"
)

const (
	setupDir  = "OmarchySetup"
	setupFile = `\EFI\OmarchySetup\grubx64.efi`
	// The volume label the Omarchy installer looks for its answers on.
	stagingLabel = "cidata"
)

// Journal records each change before the next one is made, so that any of
// them can be undone later, by another run of the program too.
type Journal struct {
	Disk         int    `json:"disk"`
	WindowsGUID  string `json:"windowsGuid"`
	WindowsSize  int64  `json:"windowsSize"` // before
	Shrunk       bool   `json:"shrunk"`
	StagingStart int64  `json:"stagingStart"`
	StagingSize  int64  `json:"stagingSize"`
	StagingGUID  string `json:"stagingGuid"`
	ESPGUID      string `json:"espGuid"`
	Loader       bool   `json:"loader"`
	BootEntry    int    `json:"bootEntry"`
	Ready        bool   `json:"ready"`
	OmarchyStart int64  `json:"omarchyStart"`
	OmarchyEnd   int64  `json:"omarchyEnd"`
}

func (r Report) espDevice() efi.Partition {
	return efi.Partition{Number: uint32(r.ESP.Number), StartLBA: uint64(r.ESP.Start / r.Disk.Sector),
		SizeLBA: uint64(r.ESP.Size / r.Disk.Sector), UniqueGUID: r.ESP.GUID}
}

// Dir is where the program keeps its journal and downloads.
func Dir() string { return filepath.Join(os.Getenv("ProgramData"), "OmarchyInstaller") }

func journalPath() string { return filepath.Join(Dir(), "journal.json") }

func (j *Journal) save() error {
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	next := journalPath() + ".new"
	file, err := os.Create(next)
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(next, journalPath())
}

// Pending returns the journal of an earlier run, or nil.
func Pending() (*Journal, error) {
	raw, err := os.ReadFile(journalPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j := &Journal{BootEntry: -1}
	return j, json.Unmarshal(raw, j)
}

// Step names what is happening, with a fraction between 0 and 1.
type Step func(name string, fraction float64)

// Stage makes room, puts the verified ISO on its own partition, and sets the
// next start to boot it. If anything fails it puts everything back.
func Stage(ctx context.Context, iso release.ISO, path string, omarchy int64, files Files, language string, step Step) (err error) {
	if len(files.Loader) == 0 || len(files.Config) == 0 {
		return errors.New("this build has no boot files")
	}
	if old, err := Pending(); err != nil || old != nil {
		return errors.Join(errors.New("an earlier setup has to be undone first"), err)
	}
	step("look", 0)
	r, err := Inspect(ctx)
	if err != nil {
		return err
	}
	staging := layout.StagingSize(iso.Size)
	if stop := r.Blockers(staging); len(stop) > 0 {
		return fmt.Errorf("this PC is not ready: %v", stop)
	}
	if r.BitLocker.Status != 0 {
		return errors.New("BitLocker is still on")
	}
	plan, err := layout.Make(r.Space(), omarchy, staging)
	if err != nil {
		return err
	}
	answers, err := layout.Answers(plan, r.LinuxDisk())
	if err != nil {
		return err
	}
	credentials, err := layout.Credentials()
	if err != nil {
		return err
	}

	j := &Journal{Disk: r.Disk.Number, WindowsGUID: r.C.GUID, WindowsSize: r.C.Size, ESPGUID: r.ESP.GUID,
		StagingStart: plan.StagingStart, StagingSize: plan.StagingSize, OmarchyStart: plan.OmarchyStart, OmarchyEnd: plan.OmarchyEnd, BootEntry: -1}
	if err := j.save(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			step("undo", 0)
			// Undo even if the user cancelled: ctx may be done already.
			if back := Undo(context.WithoutCancel(ctx)); back != nil {
				err = fmt.Errorf("%w (and putting things back failed: %v)", err, back)
			}
		}
	}()

	if plan.WindowsSize < r.C.Size {
		j.Shrunk = true
		if err := j.save(); err != nil {
			return err
		}
		stop := watchShrink(plan.WindowsSize, step)
		_, err := powershell(ctx, fmt.Sprintf(
			"Get-Partition -DiskNumber %d | Where-Object Guid -eq '%s' | Resize-Partition -Size %d", j.Disk, j.WindowsGUID, plan.WindowsSize))
		stop()
		if err != nil {
			return fmt.Errorf("making room: %w", err)
		}
		step("shrink", 1)
	}
	step("part", 0)
	raw, err := powershell(ctx, fmt.Sprintf(`
$p = New-Partition -DiskNumber %d -Offset %d -Size %d -GptType '{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}'
"$($p.Guid)"`, j.Disk, plan.StagingStart, plan.StagingSize))
	if err != nil {
		return fmt.Errorf("creating the setup partition: %w", err)
	}
	step("part", 0.3)
	j.StagingGUID = string(raw)
	if err := j.save(); err != nil {
		return err
	}
	raw, err = powershell(ctx, fmt.Sprintf(`
$p = Get-Partition -DiskNumber %d | Where-Object Guid -eq '%s'
if ($p.Offset -ne %d) { throw 'The setup partition is not where it was planned.' }
$p | Set-Partition -NoDefaultDriveLetter $true
$v = $p | Format-Volume -FileSystem NTFS -NewFileSystemLabel '%s' -Confirm:$false -Force
"$($v.Path)"`, j.Disk, j.StagingGUID, plan.StagingStart, stagingLabel))
	if err != nil {
		return fmt.Errorf("formatting the setup partition: %w", err)
	}
	step("part", 0.6)
	volume := string(raw)
	if !strings.HasPrefix(volume, `\\?\Volume{`) {
		return fmt.Errorf("unexpected volume name %q", volume)
	}

	after, err := Inspect(ctx)
	if err != nil {
		return err
	}
	if !Empty(after.Partitions, plan.OmarchyStart, plan.OmarchyEnd) {
		return errors.New("the space planned for Omarchy is not empty")
	}
	step("part", 1)

	if err := copyChecked(ctx, path, volume+"omarchy.iso", iso, step); err != nil {
		return fmt.Errorf("copying Omarchy: %w", err)
	}
	image, err := os.Open(path)
	if err != nil {
		return err
	}
	beside := splash(image, files, language)
	image.Close()
	beside["user_configuration.json"], beside["user_credentials.json"], beside["defer-provisioning"] = answers, credentials, nil
	for name, data := range beside {
		if err := writeFile(volume+name, data); err != nil {
			return err
		}
	}

	step("boot", 0)
	esp, err := volumePath(ctx, j.Disk, j.ESPGUID)
	if err != nil {
		return err
	}
	j.Loader = true
	if err := j.save(); err != nil {
		return err
	}
	if err := os.MkdirAll(esp+`EFI\`+setupDir, 0o755); err != nil {
		return err
	}
	if err := writeFile(strings.TrimSuffix(esp, `\`)+setupFile, files.Loader); err != nil {
		return err
	}
	slot, err := bootOnce(r.espDevice(), setupFile)
	j.BootEntry = slot
	if err != nil {
		return errors.Join(err, j.save())
	}
	j.Ready = true
	if err := j.save(); err != nil {
		return err
	}
	os.Remove(path) // the verified copy is on the setup partition now
	step("ready", 1)
	return nil
}

// Restart starts the prepared install. With Secure Boot on it opens the
// firmware settings on the way, the only place that can be turned off. Should
// the firmware forget the one-time start, the program opens again in Windows.
func Restart(ctx context.Context) error {
	j, err := Pending()
	if err != nil {
		return err
	}
	if j == nil || !j.Ready {
		return errors.New("nothing is prepared to install")
	}
	r, err := Inspect(ctx)
	if err != nil {
		return err
	}
	if r.ESP == nil || r.ESP.GUID != j.ESPGUID {
		return errors.New("the EFI partition is not the one that was prepared")
	}
	slot, err := bootOnce(r.espDevice(), setupFile)
	if slot >= 0 {
		j.BootEntry = slot
	}
	if err := errors.Join(err, j.save(), openAtLogon(ctx)); err != nil {
		return err
	}
	return reboot(r.SecureBoot)
}

func volumePath(ctx context.Context, disk int, guid string) (string, error) {
	raw, err := powershell(ctx, fmt.Sprintf(`
$p = Get-Partition -DiskNumber %d | Where-Object Guid -eq '%s'
"$($p.AccessPaths | Where-Object { $_ -like '\\?\Volume*' } | Select-Object -First 1)"`, disk, guid))
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(string(raw), `\\?\Volume{`) {
		return "", errors.New("Windows gives no path to the partition " + guid)
	}
	return string(raw), nil
}

func writeFile(path string, data []byte) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	if back, err := os.ReadFile(path); err != nil || !bytes.Equal(back, data) {
		return fmt.Errorf("%s was not written correctly (%v)", filepath.Base(path), err)
	}
	return nil
}

// copyChecked copies the ISO and reads the copy back against its checksum.
func copyChecked(ctx context.Context, from, to string, iso release.ISO, step Step) error {
	pass := func(source, name string, w io.Writer) error {
		in, err := os.Open(source)
		if err != nil {
			return err
		}
		defer in.Close()
		buffer, done := make([]byte, 4<<20), int64(0)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := in.Read(buffer)
			if _, werr := w.Write(buffer[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			// Let the disk keep up, or the bar would end long before the copy does.
			if file, ok := w.(*os.File); ok && done%(128<<20) == 0 {
				if err := file.Sync(); err != nil {
					return err
				}
			}
			step(name, float64(done)/float64(iso.Size))
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if err := errors.Join(pass(from, "copy", out), out.Sync(), out.Close()); err != nil {
		return err
	}
	sum := sha256.New()
	if err := pass(to, "check", sum); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != iso.SHA256 {
		return errors.New("the copy does not match")
	}
	return nil
}

// Undo removes what Stage added and gives Windows its space back, as far as
// the space is still free: after an install, that is the setup partition's.
func Undo(ctx context.Context) error {
	j, err := Pending()
	if err != nil || j == nil {
		return err
	}
	var problems []error
	if j.BootEntry >= 0 {
		problems = append(problems, forgetBoot(j.BootEntry))
	}
	if j.Loader {
		if esp, err := volumePath(ctx, j.Disk, j.ESPGUID); err != nil {
			problems = append(problems, err)
		} else {
			if err := os.Remove(strings.TrimSuffix(esp, `\`) + setupFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				problems = append(problems, err)
			}
			os.Remove(esp + `EFI\` + setupDir)
		}
	}
	// The partition goes only if its place, GUID and label are all ours. If we
	// stopped before noting the GUID, its exact size stands in for it.
	_, err = powershell(ctx, fmt.Sprintf(`
$p = Get-Partition -DiskNumber %d | Where-Object Offset -eq %d
if ($p -and $(if ('%s') { $p.Guid -eq '%s' } else { $p.Size -eq %d })) {
  $v = $p | Get-Volume
  if ($v.FileSystemLabel -and $v.FileSystemLabel -ne '%s') { throw 'The setup partition holds something else; it was left alone.' }
  $p | Remove-Partition -Confirm:$false
}
if ($%t) {
  $c = Get-Partition -DiskNumber %d | Where-Object Guid -eq '%s'
  $max = ($c | Get-PartitionSupportedSize).SizeMax
  $size = [Math]::Min([long]$max, [long]%d)
  if ($size -gt $c.Size) { $c | Resize-Partition -Size $size }
}`, j.Disk, j.StagingStart, j.StagingGUID, j.StagingGUID, j.StagingSize, stagingLabel, j.Shrunk, j.Disk, j.WindowsGUID, j.WindowsSize))
	problems = append(problems, err, ForgetLogon(ctx))
	if err := errors.Join(problems...); err != nil {
		return err
	}
	if self, err := os.Executable(); err == nil && strings.EqualFold(self, installedPath()) {
		// A running program can't delete itself; Windows does it at the next start.
		name, _ := windows.UTF16PtrFromString(self)
		windows.MoveFileEx(name, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
	} else {
		os.Remove(installedPath())
	}
	return os.Remove(journalPath())
}
