#Requires -Version 5.1
#Requires -RunAsAdministrator

[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$AdapterName,

    [string]$Address = '10.66.0.1',

    [ValidateRange(1, 65535)]
    [int]$Port = 8080
)

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [Console]::OutputEncoding
$adapter = Get-NetAdapter -Name $AdapterName -ErrorAction Stop
if (-not $adapter.HardwareInterface -or [string]$adapter.MediaType -notmatch '802\.3') {
    throw "脚本只允许修复物理有线网卡。"
}

$bridge = Get-NetAdapterBinding -Name $adapter.Name -ComponentID 'ms_bridge' -ErrorAction SilentlyContinue
if ($null -ne $bridge -and $bridge.Enabled) {
    throw "该网卡已加入网络桥，拒绝自动修复。"
}
$conflicts = @(Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '10.66.0.0/24' -ErrorAction SilentlyContinue |
    Where-Object { $_.InterfaceIndex -ne $adapter.ifIndex })
if ($conflicts.Count -gt 0) {
    throw "其他网卡正在使用 10.66.0.0/24，拒绝自动修复。"
}

$sharingManager = New-Object -ComObject HNetCfg.HNetShare
foreach ($connection in $sharingManager.EnumEveryConnection()) {
    $configuration = $sharingManager.INetSharingConfigurationForINetConnection($connection)
    if ($configuration.SharingEnabled) {
        throw "检测到 ICS 已启用，拒绝自动修复。"
    }
}

Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.PrefixOrigin -ne 'WellKnown' } |
    Remove-NetIPAddress -Confirm:$false -ErrorAction SilentlyContinue
Get-NetRoute -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue |
    Remove-NetRoute -Confirm:$false -ErrorAction SilentlyContinue

Set-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -Dhcp Disabled -Forwarding Disabled
Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ResetServerAddresses
New-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -IPAddress $Address -PrefixLength 24 | Out-Null

$profile = Get-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue | Select-Object -First 1
if ($null -ne $profile) {
    Set-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -NetworkCategory Private
}

$firewallRuleName = "MiniChat-LAN-$($adapter.ifIndex)-TCP-$Port"
Remove-NetFirewallRule -Name $firewallRuleName -ErrorAction SilentlyContinue
New-NetFirewallRule -Name $firewallRuleName -DisplayName 'MiniChat team LAN' -Direction Inbound -Action Allow `
    -Protocol TCP -LocalPort $Port -LocalAddress $Address -RemoteAddress '10.66.0.0/24' `
    -InterfaceAlias $adapter.Name -Profile Any | Out-Null

[PSCustomObject]@{
    Repaired = $true
    Adapter  = $adapter.Name
    Address  = $Address
} | ConvertTo-Json -Compress
