package host

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

//go:embed inspect.ps1
var inspectScript string

func powershell(ctx context.Context, script string) ([]byte, error) {
	script = "$ProgressPreference='SilentlyContinue';$ErrorActionPreference='Stop'\n" +
		"[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)\n" +
		"try {\n" + script + "\n} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
	var wide bytes.Buffer
	binary.Write(&wide, binary.LittleEndian, utf16.Encode([]rune(script)))
	exe := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.CommandContext(ctx, exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(wide.Bytes()))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(problem.String()); text != "" {
			return nil, errors.New(text)
		}
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

// Inspect reads the PC. It changes nothing.
func Inspect(ctx context.Context) (Report, error) {
	var r Report
	raw, err := powershell(ctx, inspectScript)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("reading this PC: %w", err)
	}
	return r, nil
}

const volumeQuery = `
$v = Get-CimInstance -Namespace root\cimv2\Security\MicrosoftVolumeEncryption -ClassName Win32_EncryptableVolume -Filter "DriveLetter='$($env:SystemDrive)'"
`

// Unlock turns BitLocker off and waits until Windows has decrypted the disk.
func Unlock(ctx context.Context, step Step) error {
	started := false
	for {
		raw, err := powershell(ctx, volumeQuery+`
$s = Invoke-CimMethod -InputObject $v -MethodName GetConversionStatus
if ($s.ReturnValue -ne 0) { throw ('BitLocker did not answer (0x{0:X8}).' -f $s.ReturnValue) }
"$($s.ConversionStatus) $($s.EncryptionPercentage)"`)
		if err != nil {
			return err
		}
		var status, percent int
		if _, err := fmt.Sscan(string(raw), &status, &percent); err != nil {
			return fmt.Errorf("reading BitLocker: %q", raw)
		}
		if status == 0 {
			if started {
				step("unlock", 1)
			}
			return nil
		}
		if status != 3 { // 3 is decryption under way
			if started {
				return errors.New("Windows stopped decrypting the disk")
			}
			if _, err := powershell(ctx, volumeQuery+`
$r = Invoke-CimMethod -InputObject $v -MethodName Decrypt
if ($r.ReturnValue -ne 0) { throw ('BitLocker could not be turned off (0x{0:X8}).' -f $r.ReturnValue) }`); err != nil {
				return err
			}
			percent = 100
		}
		started = true
		step("unlock", float64(100-percent)/100)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

const logonTask = "Omarchy Installer"

// installedPath is a copy only administrators can replace, as it is opened
// with administrator rights.
func installedPath() string {
	return filepath.Join(os.Getenv("ProgramFiles"), "Omarchy Installer", "Omarchy Installer.exe")
}

// openAtLogon opens this program once more the next time Windows starts.
func openAtLogon(ctx context.Context) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if !strings.EqualFold(self, installedPath()) {
		data, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(installedPath()), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(installedPath(), data, 0o755); err != nil {
			return err
		}
	}
	_, err = powershell(ctx, fmt.Sprintf(`
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
Register-ScheduledTask -TaskName '%s' -Force -Action (New-ScheduledTaskAction -Execute '%s' -Argument '--resume') -Trigger (New-ScheduledTaskTrigger -AtLogOn -User $user) -Principal (New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest) -Settings (New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit 0) | Out-Null`,
		logonTask, installedPath()))
	return err
}

// ForgetLogon takes back openAtLogon.
func ForgetLogon(ctx context.Context) error {
	_, err := powershell(ctx, fmt.Sprintf(`Get-ScheduledTask | Where-Object TaskName -eq '%s' | Unregister-ScheduledTask -Confirm:$false`, logonTask))
	return err
}

func reboot(settings bool) error {
	if settings && CanOpenSettings() {
		if err := requestSettings(); err != nil {
			return err
		}
	}
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), `System32\shutdown.exe`), "/r", "/t", "0")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}
