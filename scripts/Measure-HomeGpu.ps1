<#
.SYNOPSIS
  用 mygo v0.9.0 的 D3D11 Offscreen timestamp 测 Sukimi 首页 GPU 帧时间。

.DESCRIPTION
  只使用虚构 demo 数据和 homeHarness。脚本把 mygo 复制到
  .claude/work/home-gpu/mygo，生成临时 modfile、overlay 源码和
  root probe test，然后运行一个 label 的测试二进制。

  每次测试先 warmup 8 帧，再测 40 帧，滚动步长为 ±0.37 DIP。
  输出 metrics.jsonl 和 hero/modules 两张 GPU back buffer PNG。
  不启动显示窗口，不修改 go.mod，不修改 module cache。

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
$WorkRoot = [IO.Path]::GetFullPath((Join-Path $RepoRoot '.claude\work\home-gpu'))
$RunRoot = [IO.Path]::GetFullPath((Join-Path $WorkRoot ('run-' + $Label)))
$MyGoCopy = [IO.Path]::GetFullPath((Join-Path $WorkRoot 'mygo'))
$TemplateRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot 'homegpu'))
$Jsonl = Join-Path $RunRoot 'metrics.jsonl'
$Artifacts = Join-Path $RunRoot 'png'
$Overlay = Join-Path $RunRoot 'overlay.json'
$GeneratedMod = Join-Path $RunRoot 'probe.mod'
$GeneratedSum = Join-Path $RunRoot 'probe.sum'
$GeneratedHeadless = Join-Path $RunRoot 'headless.go'
$GeneratedBridge = Join-Path $RunRoot 'ui_bridge.go'
$GeneratedD3D = Join-Path $RunRoot 'd3d11_overlay.go'
$GeneratedProbe = Join-Path $RunRoot 'root_probe_test.go'

function Assert-UnderWorkRoot([string]$Path) {
    $full = [IO.Path]::GetFullPath($Path)
    $root = $WorkRoot.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
    if (-not $full.StartsWith($root, [StringComparison]::OrdinalIgnoreCase)) {
        throw "路径不在 .claude/work/home-gpu 下：$full"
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
            throw "找不到测试二进制：$TestBinary"
        }
    } else {
        if (-not (Test-Path -LiteralPath $Go -PathType Leaf)) {
            throw "找不到 Go：$Go"
        }
        if (-not (Test-Path -LiteralPath $TemplateRoot -PathType Container)) {
            throw "找不到模板目录：$TemplateRoot"
        }

        $moduleCache = (& $Go env GOMODCACHE).Trim()
        if ($LASTEXITCODE -ne 0 -or -not $moduleCache) {
            throw "go env GOMODCACHE 失败"
        }
        $myGoSource = Join-Path $moduleCache 'github.com\egoist\mygo@v0.9.0'
        if (-not (Test-Path -LiteralPath $myGoSource -PathType Container)) {
            throw "找不到 mygo v0.9.0：$myGoSource"
        }

        Remove-WorkPath $MyGoCopy
        try {
            Copy-Item -LiteralPath $myGoSource -Destination $MyGoCopy -Recurse -Force

            Write-Utf8Lf $GeneratedBridge (Get-Content -LiteralPath (Join-Path $TemplateRoot 'ui_bridge.go.tmpl') -Raw)
            Write-Utf8Lf $GeneratedD3D (Get-Content -LiteralPath (Join-Path $TemplateRoot 'd3d11_overlay.go.tmpl') -Raw)
            Write-Utf8Lf $GeneratedProbe (Get-Content -LiteralPath (Join-Path $TemplateRoot 'root_probe_test.go.tmpl') -Raw)

            $headlessSource = [IO.File]::ReadAllText((Join-Path $MyGoCopy 'ui\headless.go'))
            $old = "`th.img.Render(s)"
            $new = "`tif !h.sukimiGPURender(s) {`n`t`th.img.Render(s)`n`t}"
            $matches = [regex]::Matches($headlessSource, [regex]::Escape($old)).Count
            if ($matches -ne 1) {
                throw "headless.go 的 h.img.Render(s) 匹配数为 $matches，期望 1"
            }
            Write-Utf8Lf $GeneratedHeadless $headlessSource.Replace($old, $new)

            $overlayMap = @{
                Replace = @{
                    (Join-Path $MyGoCopy 'ui\headless.go') = $GeneratedHeadless
                    (Join-Path $MyGoCopy 'ui\sukimi_gpu_bridge.go') = $GeneratedBridge
                    (Join-Path $MyGoCopy 'internal\gpu\d3d11\sukimi_gpu_overlay.go') = $GeneratedD3D
                    (Join-Path $RepoRoot 'zz_homegpu_overlay_test.go') = $GeneratedProbe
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
            $TestBinary = Join-Path $binDir ("homegpu-$Label.test.exe")
            Push-Location $RepoRoot
            try {
                $env:GOWORK = 'off'
                & $Go test -c -modfile $GeneratedMod -overlay $Overlay -o $TestBinary .
                if ($LASTEXITCODE -ne 0) {
                    throw "构建测试二进制失败"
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
    Push-Location $RepoRoot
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
        throw "GPU 测量失败，退出码 $testExit"
    }

    if (-not (Test-Path -LiteralPath $Jsonl -PathType Leaf)) {
        throw "测试未产生 GPU 计量结果"
    }
    $results = @(Get-Content -LiteralPath $Jsonl | ForEach-Object { $_ | ConvertFrom-Json })
    if ($results.Count -ne 2 -or @($results.scenario | Sort-Object -Unique).Count -ne 2) {
        throw "需要 hero 和 modules 两个场景的结果"
    }
    foreach ($result in $results) {
        if ($result.label -ne $Label -or $result.scenario -notin @('hero', 'modules') -or
            -not $result.accelerated -or $result.error -or $result.workcounts.errors -ne 0 -or
            $result.workcounts.rendered -ne 40 -or $result.samples.Count -ne 40) {
            throw "GPU 测量场景未完整完成：$($result.scenario)"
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
