#Requires -Version 5.1
#Requires -RunAsAdministrator

[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$AdapterName,

    [ValidateRange(1, 65535)]
    [int]$Port = 8080,

    [switch]$KeepNetworkConfiguration
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path $PSScriptRoot -Parent
$executable = Join-Path $projectRoot 'MiniChat.exe'
if (-not (Test-Path -LiteralPath $executable -PathType Leaf)) {
    throw "未找到 $executable。请使用 Release 压缩包，或先执行 go build -o MiniChat.exe ."
}

$configuration = & (Join-Path $PSScriptRoot 'Configure-Network.ps1') -Role Host -AdapterName $AdapterName -Port $Port
$backupPath = $configuration.BackupPath
Write-Host "队友电脑访问：$($configuration.ChatURL)"
Write-Host "关闭 MiniChat 后将自动恢复这张网卡。断电或异常终止时请用 Restore-Network.ps1 和以下备份恢复："
Write-Host $backupPath

try {
    & $executable -listen "10.66.0.1:$Port" -data (Join-Path $projectRoot 'data')
}
finally {
    if (-not $KeepNetworkConfiguration -and -not [string]::IsNullOrWhiteSpace($backupPath)) {
        & (Join-Path $PSScriptRoot 'Restore-Network.ps1') -BackupPath $backupPath
    }
}
