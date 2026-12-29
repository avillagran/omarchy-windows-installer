#!/bin/bash
# runs in the lab container: vm.sh [extra qemu args]
mkdir -p /w/tpm; swtpm socket --tpm2 --tpmstate dir=/w/tpm --ctrl type=unixio,path=/w/tpm.sock --daemon
[[ -f /w/vars.fd ]] || cp /usr/share/OVMF/OVMF_VARS_4M.fd /w/vars.fd
exec qemu-system-x86_64 -enable-kvm -machine q35 -cpu host,hv_relaxed,hv_vapic,hv_spinlocks=0x1fff,hv_time -smp 8 -m 8G -display none -vga std \
  -drive if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd -drive if=pflash,format=raw,file=/w/vars.fd \
  -drive if=none,id=d0,format=raw,file=/w/disk.raw,cache=unsafe,discard=unmap -device nvme,serial=LAB0002,drive=d0,bootindex=2 \
  -chardev socket,id=t,path=/w/tpm.sock -tpmdev emulator,id=t0,chardev=t -device tpm-crb,tpmdev=t0 \
  -device qemu-xhci -device usb-kbd -device usb-tablet -nic user,model=e1000e,hostfwd=tcp::2222-:22 \
  -qmp unix:/w/qmp,server,nowait "$@"
