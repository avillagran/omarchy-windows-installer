# Omarchy Installer for Windows

A Windows program that installs [Omarchy](https://omarchy.org) next to Windows, without a USB stick. It downloads the official ISO, makes room on the disk, and restarts into the unmodified Omarchy installer, which finishes by itself.

**[Download the latest release](https://github.com/avillagran/omarchy-windows-installer/releases/latest)** and back up your files first. The program is not signed, so Windows SmartScreen warns the first time.

This is not a virtual machine or a trial mode. Omarchy ends up on its own encrypted partition, and Windows stays in the start menu.

## What it does

1. **Check.** Reads the PC and lists anything that has to change first. It starts downloading the official ISO, checks its SHA-256 and verifies Omarchy's signature, all against values built into the program.
2. **Disk split.** You choose how much space Omarchy gets. Nothing has changed on the disk until you approve this step.
3. **Prepare.** Once the ISO is verified, turns BitLocker off and waits for Windows to decrypt the disk, shrinks `C:`, creates a setup partition right after it, copies the ISO there and reads it back, and puts a small GRUB on the EFI partition.
4. **Restart.** Asks the firmware to start that GRUB once. Until you press this button, turning the PC off and on just starts Windows. With Secure Boot on, the PC opens its firmware settings first, because Windows cannot turn it off. If the firmware forgets the one-time start, the program opens again in Windows and tries once more by itself. Omarchy installs into the planned free space, then restarts and asks for your user and password.

If a step fails, the program puts everything back, except that BitLocker stays off. Only the next start is redirected (`BootNext`); the boot order is not touched, so Windows stays the default until Omarchy is installed.

While the installer loads, the screen says so: first in plain text, then with the ISO's own splash.

Opening the program again after the install offers to give the setup partition's space back to `C:`, or to remove Omarchy.

## The Omarchy version

Each release of this program installs one Omarchy version, the one it was tested with: **4.6.3** for 0.1.1. A later ISO could start or read its answers in another way, and that would only show after the disk was changed. Omarchy updates itself once installed.

## Languages

The window is in the language Windows is in, for the 50 languages Omarchy has, and Omarchy's own setup opens in the same one. Any other language gets English. `--language <code>` asks for another, such as `--language pt-BR`. The strings are in `app/ui/i18n`, one file per language; corrections from native speakers are welcome.

## Removing Omarchy

The program finds Omarchy by the names its installer gives the partitions, `OMARCHY_EFI` and `OMARCHY_ROOT`. It takes Omarchy out of the start list once it is sure Windows is in it, deletes those two partitions, and grows `C:` back into the space. It offers nothing if there are two installs, or if anything it does not know sits between `C:` and Omarchy. Everything saved in Omarchy is lost. A removal that was interrupted finishes by itself the next time the program opens.

## Requirements

- An Intel or AMD PC that starts Windows 10 or 11 in UEFI mode, with one internal disk
- Secure Boot off, which you switch in the firmware settings when the program opens them
- 40 GB for Omarchy, about 7 GB for the setup partition, and 20 GB left free in Windows
- Storage in AHCI or NVMe mode, or Intel VMD
- USB drives unplugged, if the internal disk is SATA: Linux could give one the name the plan expects

## Build

Needs Podman. The GRUB image in `app/assets` comes from `boot/build-grub.sh`.

```sh
./build.sh
```

The result is `dist/Omarchy Installer.exe`.

`dist/omarchy-installer-cli.exe` is the same program for a terminal: `--inspect` and `--download` leave the disk layout alone, `--stage <GiB>` prepares the disk (BitLocker included), `--restart` starts the install, `--undo` takes the preparation back, and `--remove` deletes an installed Omarchy without asking. Undo does not turn BitLocker on again.

What the program notes down, and the ISO, are in `C:\ProgramData\OmarchyInstaller`, which only administrators can open.

## Layout

| Path | Contents |
| --- | --- |
| `app/internal/layout` | Where everything goes on the disk, and the answers for the Omarchy installer |
| `app/internal/host` | Reading and changing the PC, with the undo journal |
| `app/internal/release` | Which ISO is installed, and downloading and verifying it |
| `app/internal/words` | Picking the language |
| `app/internal/efi` | The firmware boot entry |
| `app/ui` | The window and its translations. Serve it (`python3 -m http.server`) and open `/?lang=de` to try it against a pretend PC |
| `boot` | The first-stage GRUB |
| `lab` | A real Windows 11 in a virtual machine, to try the whole install |

## How it relies on the ISO

The Omarchy ISO ships `/boot/grub/loopback.cfg`, so it can start from a file on a partition. It also reads its answers from a volume labelled `cidata`. The setup partition is that volume.

The answers name an exact free range on the disk (`free_space_plan`), so the installer cannot touch another partition. A random password encrypts the disk until the first start, when Omarchy adds the owner's and removes every other one.

## Trying it in a virtual machine

`lab/run.sh` installs Windows 11 unattended in QEMU and drives it over SSH. It needs Podman, KVM and a Windows 11 ISO, such as [Microsoft's evaluation image](https://www.microsoft.com/evalcenter/evaluate-windows-11-enterprise).

```sh
lab/run.sh install windows.iso
lab/run.sh ssh 'powershell -ExecutionPolicy Bypass -File state.ps1'
```

`lab/prep.ps1` turns BitLocker on and writes test files. `lab/state.ps1` prints the partitions, firmware entries and a digest of those files, to compare before and after. Copy both in first.

## Licence

MIT, see [LICENSE](LICENSE). The window is derived from the Omarchy installer for Apple silicon Macs. The program carries a GRUB image, which is GPL-3.0-or-later, built from Debian's unmodified packages by `boot/build-grub.sh`.

This is a community project, not an official Omarchy release.
