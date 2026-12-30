# Read-only: everything the app needs to know about this PC, as JSON.
$ErrorActionPreference = 'Stop'
function Try-Get([scriptblock]$Block, $Default = $null) { try { & $Block } catch { $Default } }

$letter = $env:SystemDrive.Substring(0, 1)
$c = Get-Partition -DriveLetter $letter
$disk = Get-Disk -Number $c.DiskNumber
$volume = Get-Volume -DriveLetter $letter
$parts = @(Get-Partition -DiskNumber $c.DiskNumber | Sort-Object Offset)
$next = $parts | Where-Object { $_.Offset -gt $c.Offset } | Select-Object -First 1
# The backup partition table takes the last sectors; stay a MiB clear of it.
$nextStart = if ($next) { $next.Offset } else { $disk.Size - 1MB }
$esp = $parts | Where-Object { $_.GptType -eq '{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}' } | Select-Object -First 1
$supported = Try-Get { Get-PartitionSupportedSize -DriveLetter $letter }
$bitlocker = Try-Get {
  $v = Get-CimInstance -Namespace root\cimv2\Security\MicrosoftVolumeEncryption -ClassName Win32_EncryptableVolume -Filter "DriveLetter='$($env:SystemDrive)'"
  $s = Invoke-CimMethod -InputObject $v -MethodName GetConversionStatus
  @{ status = [int]$s.ConversionStatus; percent = [int]$s.EncryptionPercentage }
} @{ status = -1; percent = 0 }
$internal = @(Get-Disk | Where-Object { $_.BusType -notin 'USB', 'SD', 'MMC', 'Virtual', 'File Backed Virtual', 'iSCSI' })
# Card readers without a card have no size.
$usb = @(Get-Disk | Where-Object { $_.BusType -eq 'USB' -and $_.Size -gt 0 })
$controllers = @(Try-Get { Get-CimInstance Win32_PnPEntity -Filter "PNPClass='SCSIAdapter' OR PNPClass='HDC'" |
    ForEach-Object { @{ name = "$($_.Name)"; id = "$($_.PNPDeviceID)" } } } @())
$battery = Try-Get { Get-CimInstance Win32_Battery | Select-Object -First 1 }
$online = Try-Get { (Get-CimInstance -Namespace root\wmi -ClassName BatteryStatus | Select-Object -First 1).PowerOnline } $true
$system = Get-CimInstance Win32_ComputerSystem

[ordered]@{
  model        = "$($system.Manufacturer) $($system.Model)".Trim()
  memory       = [long]$system.TotalPhysicalMemory
  windows      = (Get-CimInstance Win32_OperatingSystem).Caption
  build        = [int][Environment]::OSVersion.Version.Build
  arch         = "$((Get-CimInstance Win32_Processor | Select-Object -First 1).Architecture)"
  secureBoot   = [bool](Try-Get { Confirm-SecureBootUEFI } $false)
  uefi         = $env:firmware_type -eq 'UEFI'
  disk         = [ordered]@{
    number = [int]$disk.Number; name = "$($disk.FriendlyName)"; size = [long]$disk.Size; bus = "$($disk.BusType)"
    style = "$($disk.PartitionStyle)"; sector = [int]$disk.LogicalSectorSize; internalDisks = $internal.Count; usbDisks = $usb.Count
    uniqueId = "$($disk.UniqueId)"; dynamic = [bool]($parts | Where-Object { $_.GptType -eq '{af9b60a0-1431-4f62-bc68-3311714a69ad}' })
  }
  c            = [ordered]@{
    number = [int]$c.PartitionNumber; start = [long]$c.Offset; size = [long]$c.Size; free = [long]$volume.SizeRemaining
    min = if ($supported) { [long]$supported.SizeMin } else { [long]$c.Size }; next = [long]$nextStart; guid = "$($c.Guid)"; fs = "$($volume.FileSystemType)"
  }
  esp          = if ($esp) { [ordered]@{ number = [int]$esp.PartitionNumber; start = [long]$esp.Offset; size = [long]$esp.Size; guid = "$($esp.Guid)" } } else { $null }
  bitlocker    = $bitlocker
  battery      = if ($battery) { [int]$battery.EstimatedChargeRemaining } else { -1 }
  online       = [bool]$online
  controllers  = $controllers
  partitions   = @($parts | ForEach-Object { [ordered]@{ number = [int]$_.PartitionNumber; start = [long]$_.Offset; size = [long]$_.Size; type = "$($_.GptType)"; guid = "$($_.Guid)" } })
} | ConvertTo-Json -Depth 5 -Compress
