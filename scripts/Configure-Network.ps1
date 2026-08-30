#Requires -Version 5.1
#Requires -RunAsAdministrator

[CmdletBinding(SupportsShouldProcess = $true)]
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('Host', 'Client')]
    [string]$Role,

    [Parameter(Mandatory = $true)]
    [string]$AdapterName,

    [string]$Address,

    [ValidateRange(1, 65535)]
    [int]$Port = 8080,

    [string]$SessionPath,

    [switch]$Json
)

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [Console]::OutputEncoding

function Assert-SafeAdapter {
    param($Adapter, $IPInterface)

    if (-not $Adapter.HardwareInterface) {
        throw "'$($Adapter.Name)' 不是物理网卡。"
    }
    if ([string]$Adapter.MediaType -notmatch '802\.3') {
        throw "'$($Adapter.Name)' 不是有线以太网卡。脚本不会修改 Wi-Fi 或虚拟网卡。"
    }
    if ([string]$IPInterface.Forwarding -eq 'Enabled') {
        throw "该网卡启用了 IP 转发，请先检查现有网络配置。脚本没有继续修改。"
    }

    $defaultRoutes = @(Get-NetRoute -InterfaceIndex $Adapter.ifIndex -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue |
        Where-Object { $_.NextHop -ne '0.0.0.0' })
    if ($defaultRoutes.Count -gt 0) {
        throw "该网卡已有默认网关，可能正在承担正常上网。为防止断网，脚本拒绝修改。"
    }

    $configuredAddresses = @(Get-NetIPAddress -InterfaceIndex $Adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.PrefixOrigin -ne 'WellKnown' -and $_.IPAddress -notlike '169.254.*' })
    if ($configuredAddresses.Count -gt 0) {
        $addressList = @($configuredAddresses | ForEach-Object { "$($_.IPAddress)/$($_.PrefixLength)" }) -join '、'
        throw "该网卡已有 IPv4 地址（$addressList），可能正在用于其他局域网。程序拒绝自动修改。"
    }

    $conflictingRoutes = @(Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '10.66.0.0/24' -ErrorAction SilentlyContinue |
        Where-Object { $_.InterfaceIndex -ne $Adapter.ifIndex })
    if ($conflictingRoutes.Count -gt 0) {
        $names = @($conflictingRoutes | ForEach-Object { (Get-NetAdapter -InterfaceIndex $_.InterfaceIndex -ErrorAction SilentlyContinue).Name } | Where-Object { $_ }) -join '、'
        throw "其他网卡已经使用 10.66.0.0/24 网段（$names），继续配置会产生路由冲突。"
    }

    $bridge = Get-NetAdapterBinding -Name $Adapter.Name -ComponentID 'ms_bridge' -ErrorAction SilentlyContinue
    if ($null -ne $bridge -and $bridge.Enabled) {
        throw "该网卡已加入网络桥。请先人工确认并解除网络桥，脚本不会自动更改。"
    }

    try {
        $sharingManager = New-Object -ComObject HNetCfg.HNetShare
        foreach ($connection in $sharingManager.EnumEveryConnection()) {
            $configuration = $sharingManager.INetSharingConfigurationForINetConnection($connection)
            if ($configuration.SharingEnabled) {
                throw "检测到 Windows Internet 连接共享（ICS）已启用。请先人工关闭，脚本不会自动更改。"
            }
        }
    }
    catch {
        if ($_.Exception.Message -like '*ICS*') { throw }
        throw "无法确认 ICS 状态，脚本为避免误配置已停止：$($_.Exception.Message)"
    }
}

function Test-TeamAddress {
    param([string]$Value, [string]$SelectedRole)

    $parsed = $null
    if (-not [System.Net.IPAddress]::TryParse($Value, [ref]$parsed)) {
        throw "IP 地址 '$Value' 无效。"
    }
    $octets = $parsed.GetAddressBytes()
    if ($octets.Length -ne 4 -or $octets[0] -ne 10 -or $octets[1] -ne 66 -or $octets[2] -ne 0) {
        throw "专用局域网地址必须位于 10.66.0.0/24。"
    }
    if ($octets[3] -eq 0 -or $octets[3] -eq 255) {
        throw "不能使用网络地址或广播地址。"
    }
    if ($SelectedRole -eq 'Host' -and $Value -ne '10.66.0.1') {
        throw "主机固定使用 10.66.0.1。"
    }
    if ($SelectedRole -eq 'Client' -and $octets[3] -lt 2) {
        throw "客户端请使用 10.66.0.2 至 10.66.0.254，且每台电脑不能重复。"
    }
}

if ([string]::IsNullOrWhiteSpace($Address)) {
    if ($Role -eq 'Host') {
        $Address = '10.66.0.1'
    }
    else {
        throw "客户端必须通过 -Address 指定唯一地址，例如 10.66.0.2。"
    }
}
Test-TeamAddress -Value $Address -SelectedRole $Role

$adapter = Get-NetAdapter -Name $AdapterName -ErrorAction Stop
$ipInterface = Get-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction Stop
Assert-SafeAdapter -Adapter $adapter -IPInterface $ipInterface

$profile = Get-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue | Select-Object -First 1
$dns = Get-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue
$addresses = @(Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.PrefixOrigin -ne 'WellKnown' } |
    ForEach-Object {
        [PSCustomObject]@{
            IPAddress     = $_.IPAddress
            PrefixLength = $_.PrefixLength
            SkipAsSource = $_.SkipAsSource
        }
    })

$backupDirectory = Join-Path (Split-Path $PSScriptRoot -Parent) 'data\network-backups'
New-Item -ItemType Directory -Force -Path $backupDirectory | Out-Null
$backupPath = Join-Path $backupDirectory ("{0}-{1}-{2}.json" -f $Role.ToLowerInvariant(), $adapter.ifIndex, (Get-Date -Format 'yyyyMMdd-HHmmss-fff'))
$firewallRuleName = "MiniChat-LAN-$($adapter.ifIndex)-TCP-$Port"

$snapshot = [PSCustomObject]@{
    SchemaVersion   = 1
    CreatedAt       = (Get-Date).ToString('o')
    Role            = $Role
    AdapterName     = $adapter.Name
    InterfaceGuid   = [string]$adapter.InterfaceGuid
    InterfaceIndex  = $adapter.ifIndex
    Dhcp            = [string]$ipInterface.Dhcp
    Addresses       = $addresses
    DnsAddresses    = @($dns.ServerAddresses)
    ProfileCategory = if ($null -ne $profile) { [string]$profile.NetworkCategory } else { $null }
    FirewallRule    = if ($Role -eq 'Host') { $firewallRuleName } else { $null }
}
$snapshot | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath $backupPath -Encoding UTF8

if (-not $PSCmdlet.ShouldProcess("$($adapter.Name) ($($adapter.InterfaceDescription))", "配置 MiniChat $Role 专用局域网地址 $Address/24")) {
    return
}

$sessionWritten = $false
if (-not [string]::IsNullOrWhiteSpace($SessionPath)) {
    $sessionDirectory = Split-Path -Parent $SessionPath
    if ([string]::IsNullOrWhiteSpace($sessionDirectory)) {
        $sessionDirectory = (Get-Location).Path
        $SessionPath = Join-Path $sessionDirectory $SessionPath
    }
    New-Item -ItemType Directory -Force -Path $sessionDirectory | Out-Null
    $sessionMarker = [PSCustomObject]@{
        adapterName = $adapter.Name
        backupPath  = $backupPath
        active      = $true
    }
    $temporarySessionPath = "$SessionPath.$([Guid]::NewGuid().ToString('N')).tmp"
    try {
        $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
        [System.IO.File]::WriteAllText($temporarySessionPath, ($sessionMarker | ConvertTo-Json -Compress), $utf8NoBom)
        Move-Item -LiteralPath $temporarySessionPath -Destination $SessionPath -Force
        $sessionWritten = $true
    }
    finally {
        Remove-Item -LiteralPath $temporarySessionPath -Force -ErrorAction SilentlyContinue
    }
}

try {
    Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.PrefixOrigin -ne 'WellKnown' } |
        Remove-NetIPAddress -Confirm:$false -ErrorAction SilentlyContinue

    Set-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -Dhcp Disabled
    Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ResetServerAddresses
    New-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -IPAddress $Address -PrefixLength 24 | Out-Null

    $newProfile = Get-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -ne $newProfile) {
        Set-NetConnectionProfile -InterfaceIndex $adapter.ifIndex -NetworkCategory Private
    }

    if ($Role -eq 'Host') {
        Remove-NetFirewallRule -Name $firewallRuleName -ErrorAction SilentlyContinue
        New-NetFirewallRule -Name $firewallRuleName -DisplayName 'MiniChat team LAN' -Direction Inbound -Action Allow `
            -Protocol TCP -LocalPort $Port -LocalAddress $Address -RemoteAddress '10.66.0.0/24' `
            -InterfaceAlias $adapter.Name -Profile Any | Out-Null
    }
}
catch {
    $configurationError = $_
    Write-Warning "配置失败，正在自动恢复原始网卡配置：$($configurationError.Exception.Message)"
    $restored = $false
    try {
        & (Join-Path $PSScriptRoot 'Restore-Network.ps1') -BackupPath $backupPath
        $restored = $true
    }
    catch {
        Write-Warning "自动恢复也失败。请使用以下备份手动恢复：$backupPath。错误：$($_.Exception.Message)"
    }
    if ($restored -and $sessionWritten) {
        Remove-Item -LiteralPath $SessionPath -Force -ErrorAction SilentlyContinue
    }
    throw $configurationError
}

$result = [PSCustomObject]@{
    Role       = $Role
    Adapter    = $adapter.Name
    Address    = $Address
    BackupPath = $backupPath
    ChatURL    = "http://10.66.0.1:$Port"
}
if ($Json) {
    $result | ConvertTo-Json -Compress
}
else {
    $result
}
