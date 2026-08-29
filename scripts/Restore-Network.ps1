#Requires -Version 5.1
#Requires -RunAsAdministrator

[CmdletBinding(SupportsShouldProcess = $true)]
param(
    [Parameter(Mandatory = $true)]
    [string]$BackupPath,

    [switch]$Json
)

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [Console]::OutputEncoding
$resolvedBackup = (Resolve-Path -LiteralPath $BackupPath).Path
$snapshot = Get-Content -LiteralPath $resolvedBackup -Raw -Encoding UTF8 | ConvertFrom-Json
if ($snapshot.SchemaVersion -ne 1) {
    throw "不支持的备份格式。"
}

$adapter = Get-NetAdapter | Where-Object { [string]$_.InterfaceGuid -eq [string]$snapshot.InterfaceGuid } | Select-Object -First 1
if ($null -eq $adapter) {
    throw "找不到备份对应的物理网卡（GUID：$($snapshot.InterfaceGuid)）。"
}
if (-not $PSCmdlet.ShouldProcess($adapter.Name, "恢复 $($snapshot.CreatedAt) 保存的网络配置")) {
    return
}

if (-not [string]::IsNullOrWhiteSpace([string]$snapshot.FirewallRule)) {
    Remove-NetFirewallRule -Name $snapshot.FirewallRule -ErrorAction SilentlyContinue
}

Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.PrefixOrigin -ne 'WellKnown' } |
    Remove-NetIPAddress -Confirm:$false -ErrorAction SilentlyContinue

if ([string]$snapshot.Dhcp -eq 'Enabled') {
    Set-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -Dhcp Enabled
}
else {
    Set-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -Dhcp Disabled
    foreach ($savedAddress in @($snapshot.Addresses)) {
        New-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 `
            -IPAddress $savedAddress.IPAddress -PrefixLength $savedAddress.PrefixLength `
            -SkipAsSource ([bool]$savedAddress.SkipAsSource) | Out-Null
    }
}

if ([string]$snapshot.Dhcp -eq 'Enabled') {
    # DHCP-provided DNS addresses must not be restored as static DNS entries.
    Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ResetServerAddresses
}
elseif (@($snapshot.DnsAddresses).Count -gt 0) {
    Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ServerAddresses @($snapshot.DnsAddresses)
}
else {
    Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ResetServerAddresses
}

if (-not [string]::IsNullOrWhiteSpace([string]$snapshot.ProfileCategory)) {
    $profile = Get-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -ne $profile) {
        Set-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -NetworkCategory $snapshot.ProfileCategory
    }
}

$result = [PSCustomObject]@{
    Restored   = $true
    Adapter    = $adapter.Name
    BackupPath = $resolvedBackup
}
if ($Json) {
    $result | ConvertTo-Json -Compress
}
else {
    Write-Host "已恢复网卡 '$($adapter.Name)'。备份文件仍保留在：$resolvedBackup"
    $result
}
