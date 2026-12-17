<#
.SYNOPSIS
  Benchmark Sukimi's liquid-glass optics on a hardware D3D11 GPU and capture comparison images.

.DESCRIPTION
  Uses the same source overlay approach as Measure-HomeGpu.ps1 and the MyGo
  version pinned in go.mod. Does not change go.mod or the module cache, and
  does not open a window. Writes metrics.jsonl with frame times, GPU timestamps,
  backdrop VRAM usage, and captured pixel counts, plus PNG comparison images.

.EXAMPLE
  .\scripts\Measure-GlassOpticsGpu.ps1 -Label v1
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[A-Za-z0-9._-]+$')]
    [string]$Label,

    [string]$Go = 'C:\Program Files\Go\bin\go.exe'
)

$ErrorActionPreference = 'Stop'
$RepoRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
$AppDir = [IO.Path]::GetFullPath((Join-Path $RepoRoot 'internal\app'))
$WorkRoot = [IO.Path]::GetFullPath((Join-Path $RepoRoot '.claude\work\glass-gpu'))
$RunRoot = [IO.Path]::GetFullPath((Join-Path $WorkRoot ('run-' + $Label)))
$MyGoCopy = [IO.Path]::GetFullPath((Join-Path $WorkRoot 'mygo'))
$TemplateRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot 'glassgpu'))
$Jsonl = Join-Path $RunRoot 'metrics.jsonl'
$Artifacts = Join-Path $RunRoot 'png'
$Overlay = Join-Path $RunRoot 'overlay.json'
$GeneratedMod = Join-Path $RunRoot 'probe.mod'
$GeneratedSum = Join-Path $RunRoot 'probe.sum'
$GeneratedTester = Join-Path $RunRoot 'tester.go'
$GeneratedBridge = Join-Path $RunRoot 'ui_bridge.go'
$GeneratedD3D = Join-Path $RunRoot 'd3d11_overlay.go'
$GeneratedProbe = Join-Path $RunRoot 'root_probe_test.go'

function Assert-UnderWorkRoot([string]$Path) {
    $full = [IO.Path]::GetFullPath($Path)
    $root = $WorkRoot.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
    if (-not $full.StartsWith($root, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path is outside .claude/work/glass-gpu: $full"
    }
}

function Remove-WorkPath([string]$Path) {
    Assert-UnderWorkRoot $Path
    if (Test-Path -LiteralPath $Path) {
        Remove-Item -LiteralPath $Path -Recurse -Force
    }
}

function Write-Utf8Lf([string]$Path, [string]$Text) {
    $normalized = $Text -replace "`r`n", "`n"
    [IO.File]::WriteAllText($Path, $normalized, [Text.UTF8Encoding]::new($false))
}

function Resolve-MyGoSource([string]$Cache) {
    $goMod = Join-Path $RepoRoot 'go.mod'
    $hit = Get-Content -LiteralPath $goMod | Where-Object { $_ -match 'github\.com/egoist/mygo[ \t]+(v\S+)' } | Select-Object -First 1
    if (-not $hit) {
        throw "No pinned github.com/egoist/mygo dependency in go.mod"
    }
    $version = ($hit -split '\s+')[-1].Trim()
    $source = Join-Path $Cache ('github.com\egoist\mygo@' + $version)
    if (-not (Test-Path -LiteralPath $source -PathType Container)) {
        throw "MyGo ${version} is missing from the module cache at $source"
    }
    return $source
}

$SavedEnv = @{}
foreach ($name in @('CGO_ENABLED', 'GOPROXY', 'GOWORK', 'SUKIMI_OPTICS_JSONL', 'SUKIMI_OPTICS_ARTIFACTS')) {
    $SavedEnv[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

try {
    New-Item -ItemType Directory -Force -Path $WorkRoot, $RunRoot, $Artifacts | Out-Null
    $env:CGO_ENABLED = '0'
    $env:GOPROXY = 'off'
    $env:GOWORK = 'off'
    $env:SUKIMI_OPTICS_JSONL = $Jsonl
    $env:SUKIMI_OPTICS_ARTIFACTS = $Artifacts

    $moduleCache = (& $Go env GOMODCACHE).Trim()
    if ($LASTEXITCODE -ne 0 -or -not $moduleCache) {
        throw "go env GOMODCACHE failed"
    }
    $myGoSource = Resolve-MyGoSource $moduleCache

    Remove-WorkPath $MyGoCopy
    try {
        Copy-Item -LiteralPath $myGoSource -Destination $MyGoCopy -Recurse -Force

        Write-Utf8Lf $GeneratedBridge (Get-Content -LiteralPath (Join-Path $TemplateRoot 'ui_bridge.go.tmpl') -Raw)
        Write-Utf8Lf $GeneratedD3D (Get-Content -LiteralPath (Join-Path $TemplateRoot 'd3d11_overlay.go.tmpl') -Raw)
        Write-Utf8Lf $GeneratedProbe (Get-Content -LiteralPath (Join-Path $TemplateRoot 'root_probe_test.go.tmpl') -Raw)

        # 测试窗口的每一帧都经 testHost.present 交出场景；挂在这里，CPU 只在取截图时才画。
        $testerSource = [IO.File]::ReadAllText((Join-Path $MyGoCopy 'ui\tester.go'))
        $old = "`th.last = s`n"
        $new = "`th.last = s`n`th.sukimiGPURender(s)`n"
        $matches = [regex]::Matches($testerSource, [regex]::Escape($old)).Count
        if ($matches -ne 1) {
            throw "Expected one h.last = s match in tester.go, found $matches"
        }
        Write-Utf8Lf $GeneratedTester $testerSource.Replace($old, $new)

        $overlayMap = @{
            Replace = @{
                (Join-Path $MyGoCopy 'ui\tester.go') = $GeneratedTester
                (Join-Path $MyGoCopy 'ui\sukimi_gpu_bridge.go') = $GeneratedBridge
                (Join-Path $MyGoCopy 'internal\gpu\d3d11\sukimi_gpu_overlay.go') = $GeneratedD3D
                (Join-Path $AppDir 'zz_glassgpu_overlay_test.go') = $GeneratedProbe
            }
        }
        Write-Utf8Lf $Overlay ($overlayMap | ConvertTo-Json -Depth 5)

        Copy-Item -LiteralPath (Join-Path $RepoRoot 'go.mod') -Destination $GeneratedMod -Force
        Copy-Item -LiteralPath (Join-Path $RepoRoot 'go.sum') -Destination $GeneratedSum -Force
        $replacePath = './' + [IO.Path]::GetRelativePath($RepoRoot, $MyGoCopy).Replace('\', '/')
        & $Go mod edit -modfile $GeneratedMod -replace "github.com/egoist/mygo=$replacePath"
        if ($LASTEXITCODE -ne 0) {
            throw "go mod edit failed"
        }

        $binDir = Join-Path $WorkRoot 'bin'
        New-Item -ItemType Directory -Force -Path $binDir | Out-Null
        $TestBinary = Join-Path $binDir ("glassgpu-$Label.test.exe")
        Push-Location $RepoRoot
        try {
            & $Go test -c -modfile $GeneratedMod -overlay $Overlay -o $TestBinary ./internal/app
            if ($LASTEXITCODE -ne 0) {
                throw "Failed to build the glass GPU probe"
            }
        } finally {
            Pop-Location
        }
    } finally {
        Remove-WorkPath $MyGoCopy
    }

    if (Test-Path -LiteralPath $Jsonl) {
        Remove-Item -LiteralPath $Jsonl
    }
    Push-Location $AppDir
    try {
        & $TestBinary '-test.run=^TestGlassOpticsGPUProbe$' '-test.v'
        $testExit = $LASTEXITCODE
    } finally {
        Pop-Location
    }

    Write-Host "label       $Label"
    Write-Host "jsonl       $Jsonl"
    Write-Host "png         $Artifacts"
    if ($testExit -ne 0) {
        exit $testExit
    }
} finally {
    foreach ($name in $SavedEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $SavedEnv[$name], 'Process')
    }
}
