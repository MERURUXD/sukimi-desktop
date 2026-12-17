<#
.SYNOPSIS
  Measure Sukimi's Home GPU frame time using D3D11 offscreen timestamps.

.DESCRIPTION
  Uses the MyGo version pinned in go.mod and synthetic demo data from
  homeHarness. Copies MyGo to .claude/work/home-gpu/mygo and uses a temporary
  module file and source overlay to run the probe for one label.

  Warms up with 8 frames, then measures 40 frames with scroll steps of
  plus or minus 0.37 DIP. Writes metrics.jsonl and GPU back-buffer PNGs
  for the hero and modules scenarios. Does not open a window or change
  go.mod or the module cache.

.EXAMPLE
  .\scripts\Measure-HomeGpu.ps1 -Label baseline
  .\scripts\Measure-HomeGpu.ps1 -Label candidate -TestBinary .claude/work/home-gpu/bin/candidate.test.exe
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[A-Za-z0-9._-]+$')]
    [string]$Label,

    [string]$TestBinary,

    [string]$Go = 'C:\Program Files\Go\bin\go.exe'
)

$ErrorActionPreference = 'Stop'
$RepoRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
$AppDir = [IO.Path]::GetFullPath((Join-Path $RepoRoot 'internal\app'))
$WorkRoot = [IO.Path]::GetFullPath((Join-Path $RepoRoot '.claude\work\home-gpu'))
$RunRoot = [IO.Path]::GetFullPath((Join-Path $WorkRoot ('run-' + $Label)))
$MyGoCopy = [IO.Path]::GetFullPath((Join-Path $WorkRoot 'mygo'))
$TemplateRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot 'homegpu'))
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
        throw "Path is outside .claude/work/home-gpu: $full"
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

# 从 go.mod 读 mygo 版本，拼出模块缓存里的源码目录；版本变了不用改脚本。
# $Cache 是调用方跑 go env GOMODCACHE 拿到的路径（脚本在 GOPROXY=off 下跑，助记名在这时也解析不了）。
function Resolve-MyGoSource([string]$Cache) {
    $goMod = Join-Path $RepoRoot 'go.mod'
    if (-not (Test-Path -LiteralPath $goMod -PathType Leaf)) {
        throw "go.mod not found: $goMod"
    }
    # 认带版本的那一行：tool 段里 `github.com/egoist/mygo/cmd/mygo` 后面没有版本，不会撞上。
    # 不用 ^ 开头的整行正则：require 是单行还是 `require (` 块都支持的写法，直接取行尾那个版本号。
    $hit = Get-Content -LiteralPath $goMod | Where-Object { $_ -match 'github\.com/egoist/mygo[ \t]+(v\S+)' } | Select-Object -First 1
    if (-not $hit) {
        throw "No pinned github.com/egoist/mygo dependency in $goMod"
    }
    $version = ($hit -split '\s+')[-1].Trim()
    if ($version -notmatch '^v\d+\.\d+\.\d+') {
        throw "MyGo version $version cannot be used as a module directory. Pin a concrete version in go.mod."
    }
    $source = Join-Path $Cache ('github.com\egoist\mygo@' + $version)
    if (-not (Test-Path -LiteralPath $source -PathType Container)) {
        throw "MyGo $version from go.mod is missing from the module cache at $source. Run go build or go mod download first."
    }
    return $source
}

$TaskEnvironmentNames = @('CGO_ENABLED', 'GOPROXY', 'GOWORK', 'SUKIMI_DEMO', 'SUKIMI_GPU_LABEL', 'SUKIMI_GPU_JSONL', 'SUKIMI_GPU_ARTIFACTS')
$TaskSavedEnvironment = @{}
foreach ($name in $TaskEnvironmentNames) {
    $TaskSavedEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
try {
    New-Item -ItemType Directory -Force -Path $WorkRoot, $RunRoot, $Artifacts | Out-Null

    $env:CGO_ENABLED = '0'
    $env:GOPROXY = 'off'
    $env:GOWORK = 'off'
    $env:SUKIMI_DEMO = '1'
    $env:SUKIMI_GPU_LABEL = $Label
    $env:SUKIMI_GPU_JSONL = $Jsonl
    $env:SUKIMI_GPU_ARTIFACTS = $Artifacts

    $providedBinary = -not [string]::IsNullOrWhiteSpace($TestBinary)
    if ($TestBinary) {
        if ([IO.Path]::IsPathRooted($TestBinary)) {
            $TestBinary = [IO.Path]::GetFullPath($TestBinary)
        } else {
            $TestBinary = [IO.Path]::GetFullPath((Join-Path $RepoRoot $TestBinary))
        }
        Assert-UnderWorkRoot $TestBinary
        if (-not (Test-Path -LiteralPath $TestBinary -PathType Leaf)) {
            throw "Test binary not found: $TestBinary"
        }
    } else {
        if (-not (Test-Path -LiteralPath $Go -PathType Leaf)) {
            throw "Go executable not found: $Go"
        }
        if (-not (Test-Path -LiteralPath $TemplateRoot -PathType Container)) {
            throw "Template directory not found: $TemplateRoot"
        }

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
                    (Join-Path $AppDir 'zz_homegpu_overlay_test.go') = $GeneratedProbe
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
            $TestBinary = Join-Path $binDir ("homegpu-$Label.test.exe")
            Push-Location $RepoRoot
            try {
                $env:GOWORK = 'off'
                & $Go test -c -modfile $GeneratedMod -overlay $Overlay -o $TestBinary ./internal/app
                if ($LASTEXITCODE -ne 0) {
                    throw "Failed to build the test binary"
                }
            } finally {
                Pop-Location
            }
        } finally {
            Remove-WorkPath $MyGoCopy
        }
    }

    if (Test-Path -LiteralPath $Jsonl) {
        Remove-Item -LiteralPath $Jsonl
    }
    Push-Location $AppDir
    try {
        & $TestBinary '-test.run=^TestHomeGPUProbe$' '-test.v'
        $testExit = $LASTEXITCODE
    } finally {
        Pop-Location
    }

    Write-Host "label       $Label"
    Write-Host "test binary $TestBinary"
    Write-Host "jsonl       $Jsonl"
    Write-Host "png         $Artifacts"
    if (-not $providedBinary) {
        Write-Host "overlay     $Overlay"
    }

    if ($testExit -ne 0) {
        throw "GPU measurement failed with exit code $testExit"
    }

    if (-not (Test-Path -LiteralPath $Jsonl -PathType Leaf)) {
        throw "The test did not produce GPU metrics"
    }
    $results = @(Get-Content -LiteralPath $Jsonl | ForEach-Object { $_ | ConvertFrom-Json })
    if ($results.Count -ne 2 -or @($results.scenario | Sort-Object -Unique).Count -ne 2) {
        throw "Expected results for both the hero and modules scenarios"
    }
    foreach ($result in $results) {
        if ($result.label -ne $Label -or $result.scenario -notin @('hero', 'modules') -or
            -not $result.accelerated -or $result.error -or $result.workcounts.errors -ne 0 -or
            $result.workcounts.rendered -ne 40 -or $result.samples.Count -ne 40) {
            throw "GPU measurement did not complete for scenario $($result.scenario)"
        }
    }
} finally {
    foreach ($name in $TaskEnvironmentNames) {
        if ($null -eq $TaskSavedEnvironment[$name]) {
            Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue
        } else {
            [Environment]::SetEnvironmentVariable($name, $TaskSavedEnvironment[$name], 'Process')
        }
    }
}
