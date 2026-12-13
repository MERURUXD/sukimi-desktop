<#
.SYNOPSIS
  在真实硬件 D3D11 GPU 上对 Sukimi 液态玻璃光学实验管线执行性能基准与视觉对照截图采集。

.DESCRIPTION
  复用 Measure-HomeGpu.ps1 的无侵入 overlay 机制：从 go.mod 读取固定 mygo 版本，
  不修改 go.mod、不修改 module cache、不启动显示窗口。
  输出 metrics.jsonl（帧时间、GPU timestamp、backdrop 显存与捕获像素量）及 png 视觉对照图。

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
        throw "路径不在 .claude/work/glass-gpu 下：$full"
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
        throw "go.mod 里没有固定版本的 github.com/egoist/mygo 依赖"
    }
    $version = ($hit -split '\s+')[-1].Trim()
    $source = Join-Path $Cache ('github.com\egoist\mygo@' + $version)
    if (-not (Test-Path -LiteralPath $source -PathType Container)) {
        throw "模块缓存里找不到 mygo ${version}：$source"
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
        throw "go env GOMODCACHE 失败"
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
            throw "tester.go 的 h.last = s 匹配数为 $matches，期望 1"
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
            throw "go mod edit 失败"
        }

        $binDir = Join-Path $WorkRoot 'bin'
        New-Item -ItemType Directory -Force -Path $binDir | Out-Null
        $TestBinary = Join-Path $binDir ("glassgpu-$Label.test.exe")
        Push-Location $RepoRoot
        try {
            & $Go test -c -modfile $GeneratedMod -overlay $Overlay -o $TestBinary ./internal/app
            if ($LASTEXITCODE -ne 0) {
                throw "构建玻璃 GPU 探针失败"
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
