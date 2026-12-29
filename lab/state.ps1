# A snapshot of everything the installer may touch.
Get-Partition -DiskNumber 0 | Sort-Object Offset | ForEach-Object { "{0} {1} {2} {3} {4}" -f $_.PartitionNumber, $_.Offset, $_.Size, $_.Guid, ($_ | Get-Volume -ErrorAction SilentlyContinue).FileSystemLabel }
$v = Get-CimInstance -Namespace root\cimv2\Security\MicrosoftVolumeEncryption -ClassName Win32_EncryptableVolume -Filter "DriveLetter='C:'"
$s = Invoke-CimMethod $v -MethodName GetConversionStatus; "bitlocker $($s.ConversionStatus) $($s.EncryptionPercentage)"
if (Test-Path C:\keep) { "keep " + ((Get-ChildItem C:\keep -File | Sort-Object Name | Get-FileHash).Hash -join ',').GetHashCode() }
"firmware:"; bcdedit /enum firmware | Select-String 'description|bootsequence|displayorder|path'
$m = 'Q:'; mountvol $m /S; "esp: " + ((Get-ChildItem Q:\EFI -Directory).Name -join ' ')
if (Test-Path Q:\EFI\OmarchySetup) { Get-ChildItem Q:\EFI\OmarchySetup | ForEach-Object { "$($_.Name) $($_.Length)" } }; mountvol $m /D
"task: " + (Get-ScheduledTask | Where-Object TaskName -like 'Omarchy*' | ForEach-Object TaskName)
"dir: " + ((Get-ChildItem C:\ProgramData\OmarchyInstaller -ErrorAction SilentlyContinue).Name -join ' ') + ' | ' + (Test-Path 'C:\Program Files\Omarchy Installer\Omarchy Installer.exe')
