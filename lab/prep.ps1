New-Item -ItemType Directory -Force C:\keep, C:\ProgramData\OmarchyInstaller | Out-Null
$r = [Random]::new(7); 1..40 | ForEach-Object { $b = New-Object byte[] (5MB); $r.NextBytes($b); [IO.File]::WriteAllBytes("C:\keep\f$_.bin", $b) }
Initialize-Tpm -ErrorAction SilentlyContinue | Out-Null
Add-BitLockerKeyProtector C: -RecoveryPasswordProtector -WarningAction SilentlyContinue | Out-Null
Enable-BitLocker C: -TpmProtector -UsedSpaceOnly -SkipHardwareTest -WarningAction SilentlyContinue | Out-Null
manage-bde -status C:
