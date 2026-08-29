#Requires -Version 5.1

[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [Console]::OutputEncoding
$results = @()

foreach ($adapter in @(Get-NetAdapter -Physical -ErrorAction SilentlyContinue)) {
    if (-not $adapter.HardwareInterface -or [string]$adapter.MediaType -notmatch '802\.3') {
        continue
    }

    $ipInterface = Get-NetIPInterface -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue
    $defaultRoute = @(Get-NetRoute -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue |
        Where-Object { $_.NextHop -ne '0.0.0.0' }).Count -gt 0
    $bridge = Get-NetAdapterBinding -Name $adapter.Name -ComponentID 'ms_bridge' -ErrorAction SilentlyContinue
    $configuredAddresses = @(Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.PrefixOrigin -ne 'WellKnown' -and $_.IPAddress -notlike '169.254.*' })
    $hasConfiguredAddress = $configuredAddresses.Count -gt 0
    $cimAdapter = Get-CimInstance Win32_NetworkAdapter -Filter "InterfaceIndex = $($adapter.ifIndex)" -ErrorAction SilentlyContinue
    $isUsb = $null -ne $cimAdapter -and [string]$cimAdapter.PNPDeviceID -like 'USB\*'
    $safe = -not $defaultRoute -and -not $hasConfiguredAddress -and `
        ($null -eq $bridge -or -not $bridge.Enabled) -and [string]$ipInterface.Forwarding -ne 'Enabled'

    $score = 0
    if ([string]$adapter.Status -eq 'Up') { $score += 100 }
    if ($isUsb) { $score += 50 }
    if ($safe) { $score += 20 }

    $results += [PSCustomObject]@{
        Name               = $adapter.Name
        Description        = $adapter.InterfaceDescription
        InterfaceGuid      = [string]$adapter.InterfaceGuid
        InterfaceIndex     = $adapter.ifIndex
        Status             = [string]$adapter.Status
        LinkSpeed          = [string]$adapter.LinkSpeed
        IsUsb              = $isUsb
        HasDefaultGateway  = $defaultRoute
        HasConfiguredAddress = $hasConfiguredAddress
        Safe               = $safe
        Score              = $score
    }
}

$safeAdapters = @($results | Where-Object { $_.Safe } | Sort-Object Score -Descending)
$recommended = $null
if ($safeAdapters.Count -eq 1) {
    $recommended = $safeAdapters[0].Name
}
elseif ($safeAdapters.Count -gt 1 -and $safeAdapters[0].Score -gt $safeAdapters[1].Score) {
    $recommended = $safeAdapters[0].Name
}

[PSCustomObject]@{
    Recommended = $recommended
    Adapters    = @($results | Sort-Object Score -Descending)
} | ConvertTo-Json -Depth 5 -Compress
