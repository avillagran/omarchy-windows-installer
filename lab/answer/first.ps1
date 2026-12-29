Start-Transcript C:\first.log
powercfg /change standby-timeout-ac 0
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
$f='C:\ProgramData\ssh\administrators_authorized_keys'
New-Item -ItemType Directory -Force C:\ProgramData\ssh | Out-Null
Set-Content $f -Encoding ascii -Value '@KEY@'
icacls $f /inheritance:r /grant '*S-1-5-32-544:F' /grant '*S-1-5-18:F'
Set-Service sshd -StartupType Automatic; Start-Service sshd
New-NetFirewallRule -DisplayName ssh22 -Direction Inbound -Protocol TCP -LocalPort 22 -Action Allow
Stop-Transcript
