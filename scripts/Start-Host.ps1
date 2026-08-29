#Requires -Version 5.1
#Requires -RunAsAdministrator

[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$AdapterName,

    [ValidateRange(1, 65535)]
    [int]$Port = 8080
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path $PSScriptRoot -Parent
$executable = Join-Path $projectRoot 'MiniChat.exe'
if (-not (Test-Path -LiteralPath $executable -PathType Leaf)) {
    throw "未找到 $executable。请使用 Release 压缩包，或先执行 go build -o MiniChat.exe ."
}

& $executable -adapter $AdapterName -listen "10.66.0.1:$Port" -data (Join-Path $projectRoot 'data')
