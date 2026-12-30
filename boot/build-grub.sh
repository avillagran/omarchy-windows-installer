#!/bin/bash
# Builds the first-stage GRUB (x86_64 UEFI). Run inside the lab container.
set -euo pipefail
cd "$(dirname "$0")"
grub-mkstandalone -O x86_64-efi -o "${1:-omarchy-setup.efi}" --locales= --fonts= --themes= \
  --modules="part_gpt fat ntfs ntfscomp exfat iso9660 loopback search search_fs_file probe configfile linux normal echo sleep reboot efi_gop efi_uga gfxterm gfxterm_background png font smbios test" \
  "boot/grub/grub.cfg=grub-embedded.cfg"
