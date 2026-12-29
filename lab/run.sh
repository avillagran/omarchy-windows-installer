#!/bin/bash
# Runs the installer's test PC: a real Windows 11 in a VM, driven over SSH.
#   run.sh install <windows.iso>   install Windows unattended, then wait for SSH
#   run.sh start                   start it again, without the install media
#   run.sh ssh <command>           run a command in it
#   run.sh shot <name>             save the screen as WORK/<name>.png
# WORK holds the 238 GiB sparse disk. The key is LAB_KEY or ~/.ssh/id_ed25519.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=${WORK:-$HOME/.cache/omarchy-windows-lab} key=${LAB_KEY:-$HOME/.ssh/id_ed25519} image=localhost/omarchy-windows-lab
mkdir -p "$work"
vm() { podman exec omarchy-windows-lab python3 /lab/qmp.py /w/qmp "$@"; }
remote() {
  ssh -p 2222 -i "$key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile="$work/known_hosts" \
    -o LogLevel=ERROR -o ConnectTimeout=5 lab@127.0.0.1 "$@"
}
start() {
  podman run -d --init --replace --name omarchy-windows-lab --device /dev/kvm -p 127.0.0.1:2222:2222 \
    -v "$work:/w" -v "$here:/lab:ro" "$image" /lab/vm.sh "$@"
}

case ${1:-} in
install)
  podman build -q -t "$image" "$here"
  iso=$(realpath "$2") answer=$work/answer
  mkdir -p "$answer"
  cp "$here/answer/autounattend.xml" "$answer/"
  sed "s|@KEY@|$(cut -d' ' -f1,2 "$key.pub")|" "$here/answer/first.ps1" >"$answer/first.ps1"
  podman run --rm -v "$work:/w" "$image" genisoimage -quiet -J -r -V ANSWER -o /w/answer.iso /w/answer
  ln -f "$iso" "$work/windows.iso" 2>/dev/null || cp "$iso" "$work/windows.iso"
  truncate -s 0 "$work/disk.raw"
  truncate -s 238G "$work/disk.raw"
  start -device qemu-xhci,id=x2 \
    -drive if=none,id=cd,media=cdrom,readonly=on,file=/w/windows.iso -device usb-storage,drive=cd,bus=x2.0,bootindex=1 \
    -drive if=none,id=an,media=cdrom,readonly=on,file=/w/answer.iso -device usb-storage,drive=an,bus=x2.0
  # "Press any key to boot from CD"
  sleep 1.5
  for _ in {1..12}; do vm key ret >/dev/null 2>&1 || true; sleep 0.8; done
  until remote ver 2>/dev/null; do sleep 10; done
  ;;
start) start ;;
ssh) remote "${@:2}" ;;
shot) vm shot "/w/$2.png" ;;
*) sed -n '2,8s/^# \{0,1\}//p' "$0"; exit 2 ;;
esac
