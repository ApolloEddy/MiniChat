#Requires -Version 5.1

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
$adapter = Get-NetAdapter -Name $AdapterName -ErrorAction SilentlyContinue

$adapterFound = $null -ne $adapter
$adapterUp = $adapterFound -and [string]$adapter.Status -eq 'Up'
$addressConfigured = $false
$directRouteConfigured = $false
$teamDefaultGatewayEmpty = $false
$externalDefaultGatewayFound = $false
$firewallReady = $false
$forwardingDisabled = $false
$bridgeDisabled = $false
$icsDisabled = $true
$subnetConflictFree = $false
$dnsEmpty = $false

if ($adapterFound) {
    $addressConfigured = @(Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.IPAddress -eq $Address -and $_.PrefixLength -eq 24 }).Count -gt 0
    $directRouteConfigured = @(Get-NetRoute -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -DestinationPrefix '10.66.0.0/24' -ErrorAction SilentlyContinue).Count -gt 0
    $teamDefaultGatewayEmpty = @(Get-NetRoute -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue |
        Where-Object { $_.NextHop -ne '0.0.0.0' }).Count -eq 0
    $externalDefaultGatewayFound = @(Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue |
        Where-Object { $_.InterfaceIndex -ne $adapter.ifIndex -and $_.NextHop -ne '0.0.0.0' }).Count -gt 0
    $firewallRuleName = "MiniChat-LAN-$($adapter.ifIndex)-TCP-$Port"
    $firewallReady = @(Get-NetFirewallRule -Name $firewallRuleName -ErrorAction SilentlyContinue |
        Where-Object { $_.Enabled -eq 'True' -and $_.Action -eq 'Allow' }).Count -gt 0
    $ipInterface = Get-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue
    $forwardingDisabled = [string]$ipInterface.Forwarding -ne 'Enabled'
    $bridge = Get-NetAdapterBinding -Name $adapter.Name -ComponentID 'ms_bridge' -ErrorAction SilentlyContinue
    $bridgeDisabled = $null -eq $bridge -or -not $bridge.Enabled
    $subnetConflictFree = @(Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '10.66.0.0/24' -ErrorAction SilentlyContinue |
        Where-Object { $_.InterfaceIndex -ne $adapter.ifIndex }).Count -eq 0
    $dnsResult = Get-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue
    $dnsEmpty = @($dnsResult.ServerAddresses).Count -eq 0
}

try {
    $sharingManager = New-Object -ComObject HNetCfg.HNetShare
    foreach ($connection in $sharingManager.EnumEveryConnection()) {
        $configuration = $sharingManager.INetSharingConfigurationForINetConnection($connection)
        if ($configuration.SharingEnabled) {
            $icsDisabled = $false
            break
        }
    }
}
catch {
    $icsDisabled = $false
}

$healthy = $adapterFound -and $adapterUp -and $addressConfigured -and $directRouteConfigured -and `
    $teamDefaultGatewayEmpty -and $externalDefaultGatewayFound -and $firewallReady -and `
    $forwardingDisabled -and $bridgeDisabled -and $icsDisabled -and $subnetConflictFree -and $dnsEmpty
$canRepair = $adapterFound -and $bridgeDisabled -and $icsDisabled -and $subnetConflictFree

$message = if (-not $adapterFound) {
    '找不到已选择的团队网卡。'
}
elseif (-not $adapterUp) {
    '团队网卡未连接，请检查网线和交换机。'
}
elseif (-not $externalDefaultGatewayFound) {
    '未检测到其他网卡上的默认网关，请检查主办方 Wi-Fi。'
}
elseif (-not $bridgeDisabled -or -not $icsDisabled -or -not $subnetConflictFree) {
    '检测到桥接、共享或网段冲突，已停止自动修复。'
}
elseif (-not $healthy) {
    '团队网卡配置发生偏移，可以执行修复。'
}
else {
    '网络路径正常：主办方出口与团队局域网相互独立。'
}

[PSCustomObject]@{
    CheckedAt                   = (Get-Date).ToString('o')
    AdapterName                = $AdapterName
    AdapterFound               = $adapterFound
    AdapterUp                  = $adapterUp
    AddressConfigured          = $addressConfigured
    DirectRouteConfigured      = $directRouteConfigured
    TeamDefaultGatewayEmpty    = $teamDefaultGatewayEmpty
    ExternalDefaultGatewayFound = $externalDefaultGatewayFound
    FirewallReady              = $firewallReady
    ForwardingDisabled         = $forwardingDisabled
    BridgeDisabled             = $bridgeDisabled
    IcsDisabled                = $icsDisabled
    SubnetConflictFree         = $subnetConflictFree
    DnsEmpty                   = $dnsEmpty
    Healthy                    = $healthy
    CanRepair                  = $canRepair
    Message                    = $message
} | ConvertTo-Json -Compress
