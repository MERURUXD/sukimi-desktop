<#
.SYNOPSIS
  量测测试各层的耗时；支持 HEAD 与工作区交错 A/B、版本固定与漂移校正。

.DESCRIPTION
  依次跑 -Layers 指定的层，每层重复 -Runs 次，用 Stopwatch 量墙钟，
  并解析 testall 的汇总行；-QuickShards 里的分片数各补跑一次快速层。
  结果写成一份字段固定的 JSON，同时打印一张汇总表。

  各层命令：
    quick        go run ./internal/tools/testall -quick
    full         go run ./internal/tools/testall
    race-subpkg  go test -race -count=1 -short ./internal/...

  A/B 对比（-Root 与 -AbRoot）：
    逐层、逐轮交错跑两棵树，奇数轮先 A 后 B、偶数轮先 B 后 A，
    把机器漂移摊到两边。要求 -Runs >= 3，结论取中位数，不看单轮。
    A/B 配置下不允许 -QuickShards：分片扫描只跑主根，会污染对比。
    每轮还会读两棵树各自的耗时表，算「同一批测试」的逐测试耗时比中位数，
    作为机器漂移基准；测试集合相同（没有拆分/改名）时，这个比值就是纯漂移。

  版本固定：JSON 的 script.version / script.sha256 记录本次运行的脚本版本与哈希；
  一次调用里两棵树共用同一份脚本，避免「基线/复测用了不同脚本」。
  JSON 还记录每棵树的 commit / dirty / diffSha256，以及每轮前后的 CPU 负载与
  热区温度（取得到时），便于核对两轮是否同条件。顶层 git 是主根（roots[0].git）
  的副本：只读顶层字段的旧摘要工具也能读到真实 commit / dirty / diffSha256，
  不会再把有改动的树显示成「未记录 / 脏文件 0」。

  -PinTimes（强烈建议 A/B 时用）：
    testall 用上一轮的逐测试耗时做 LPT 分片。两棵树共用一份会被每轮改写的表时，
    先跑的一棵可能拿着 quick 表跑 full（重测试记 0），分片严重失衡，形成假差异。
    加 -PinTimes 后，开跑前把 quick / full 两张表各存一份，之后每轮开始前写回同一份，
    两棵树、每一轮的分片输入完全相同。要求这两张表已经存在且由对应层写出过
    （先跑一次预热），JSON 的 seeds 记录各自的 sha256 / count / sum。

  耗时表：每个 quick / full 轮跑完都读一遍该轮的耗时表（全套 test-times.json、
  快速层 test-times-quick.json），记进 timesRuns；顶层 times 只保存
  「默认分片数（shard 为空）」的轮，分片扫描的表单独放在 timesRuns 里，
  不再出现「拿 n=10 扫描的表当快速层默认轮」的混淆。

  每次运行还记录四项现场数据（都落在 Stopwatch 之外，不影响 seconds）：
    failureTail    输出末尾 40 行非空内容，失败后不用翻终端也能查到原因；
    timeWaitBefore / timeWaitAfter   netstat 里 TIME_WAIT 的行数，看本地端口池压力
                   （只记录压力，不当作失败原因的推断）；
    timesSumBefore / timesSumAfter   该轮开始与结束时对应耗时表的合计；失败轮 testall
                   不写表时二者相同，解决「times 只留最后一次快照」的问题。

  本文件存成 UTF-8 带 BOM：Windows PowerShell 5.1 读无 BOM 的 .ps1 时按系统
  ANSI 代码页解码（简体中文系统是 GB2312），中文会被读成乱码，注释里的中文
  还可能吞掉换行导致脚本解析失败。带 BOM 时 PS 5.1 与 PS 7 都按 UTF-8 读。

.PARAMETER Runs
  每层重复次数，默认 2；用 -AbRoot 时至少 3。

.PARAMETER Layers
  逗号分隔的层名，默认 quick,full,race-subpkg。

.PARAMETER QuickShards
  逗号分隔的分片数；每个 n 以 quick 层补跑一次，需要 -Layers 里有 quick。
  A/B 配置下不能用。

.PARAMETER PinTimes
  每轮开始前把开跑时的 quick / full 耗时表写回，固定分片输入，供 A/B 用。

.PARAMETER Root
  要量测的仓库根，默认是本脚本所在仓库。可以是 git worktree 的另一个目录。

.PARAMETER AbRoot
  第二棵仓库根；给出时两棵树逐轮交错测量（A/B）。

.PARAMETER RootName
  -Root 在 JSON 里的名字，默认 working；A/B 时默认 candidate。

.PARAMETER AbName
  -AbRoot 在 JSON 里的名字，A/B 时默认 baseline。

.PARAMETER Label
  这次量测的名字，写进 JSON 的 label（例如 baseline、candidate）。

.PARAMETER Out
  JSON 输出路径；相对路径按 -Root 的仓库根算。

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File scripts/Measure-TestSpeed.ps1 `
    -Runs 1 -Layers quick -Label smoke -Out temp/measure-smoke.json

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File scripts/Measure-TestSpeed.ps1 `
    -Runs 3 -Layers quick,full -Root . -AbRoot ../sukimi-head `
    -RootName optimized -AbName head -Label ab -Out temp/measure-ab.json
#>
[CmdletBinding()]
param(
    [ValidateRange(1, 100)]
    [int]$Runs = 2,

    [string]$Layers = 'quick,full,race-subpkg',

    [string]$QuickShards,

    [string]$Root,

    [string]$AbRoot,

    [string]$RootName,

    [string]$AbName,

    [switch]$PinTimes,

    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$Label,

    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$Out
)

$ErrorActionPreference = 'Stop'

$ScriptVersion = 3
$ScriptSha256 = ''
try {
    $ScriptSha256 = (Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash.ToLowerInvariant()
} catch {
    Write-Warning "算不出本脚本的 SHA256：$($_.Exception.Message)"
}

$KnownLayers = @('quick', 'full', 'race-subpkg')

# testall 的汇总行：ok|FAIL <pkg> <N> 个测试分 <M> 个进程，最慢一份 <S>s，总计 <T>s
$SummaryPattern = '(?m)^(ok|FAIL)[ \t]+(\S+)[ \t]+(\d+)[ \t]+个测试分[ \t]+(\d+)[ \t]+个进程，最慢一份[ \t]+([0-9]+(?:\.[0-9]+)?)s，总计[ \t]+([0-9]+(?:\.[0-9]+)?)s[ \t]*$'

$TimesFiles = [ordered]@{}
if ($env:LOCALAPPDATA) {
    $cacheDirectory = Join-Path $env:LOCALAPPDATA 'sukimi-desktop'
    $TimesFiles['full'] = Join-Path $cacheDirectory 'test-times.json'
    $TimesFiles['quick'] = Join-Path $cacheDirectory 'test-times-quick.json'
} else {
    Write-Warning 'LOCALAPPDATA 为空，读不到 test-times 文件'
}

# .NET Framework 的 ProcessStartInfo 没有 ArgumentList（那是 .NET Core），只能拼字符串。
# 本脚本的参数都不含空白，这里仍按惯例给含空白或引号的参数补引号。
function Join-Arguments {
    param([string[]]$Arguments = @())

    $parts = @()
    foreach ($argument in $Arguments) {
        if ($null -eq $argument) { continue }
        if ($argument -match '[\s"]') {
            $parts += '"' + ($argument -replace '"', '\"') + '"'
        } else {
            $parts += $argument
        }
    }
    return ($parts -join ' ')
}

# 外部命令一律走这里，不用 & 调：
#   - stdout/stderr 按 UTF-8 读（简体中文 Windows 的控制台代码页是 GB2312，
#     直接调会把 Go 输出里的中文读成乱码）；
#   - Stopwatch 夹住整条命令，拿到墙钟秒；
#   - 进程起不来（可执行文件不在 PATH）不抛异常，返回 ExitCode = -1。
function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [string[]]$Arguments = @(),
        [string]$WorkingDirectory
    )

    if ([string]::IsNullOrWhiteSpace($WorkingDirectory)) {
        $WorkingDirectory = (Get-Location).Path
    }

    $startInfo = New-Object System.Diagnostics.ProcessStartInfo
    $startInfo.FileName = $FilePath
    $startInfo.Arguments = Join-Arguments $Arguments
    $startInfo.WorkingDirectory = $WorkingDirectory
    $startInfo.UseShellExecute = $false
    $startInfo.CreateNoWindow = $true
    $startInfo.RedirectStandardOutput = $true
    $startInfo.RedirectStandardError = $true
    $utf8 = New-Object System.Text.UTF8Encoding($false)
    $startInfo.StandardOutputEncoding = $utf8
    $startInfo.StandardErrorEncoding = $utf8

    $process = New-Object System.Diagnostics.Process
    $process.StartInfo = $startInfo
    $watch = [System.Diagnostics.Stopwatch]::StartNew()
    $startError = $null
    try {
        [void]$process.Start()
    } catch {
        $startError = $_.Exception.Message
    }
    if ($null -ne $startError) {
        $watch.Stop()
        return [pscustomobject]@{
            ExitCode = -1
            StdOut   = ''
            StdErr   = $startError
            Seconds  = [Math]::Round($watch.Elapsed.TotalSeconds, 3)
        }
    }

    # 两个流同时读，避免其中一个写满管道时互相等死
    $stdoutTask = $process.StandardOutput.ReadToEndAsync()
    $stderrTask = $process.StandardError.ReadToEndAsync()
    $process.WaitForExit()
    $stdout = $stdoutTask.Result
    $stderr = $stderrTask.Result
    $watch.Stop()

    $exitCode = -1
    if ($null -ne $process.ExitCode) { $exitCode = [int]$process.ExitCode }

    return [pscustomobject]@{
        ExitCode = $exitCode
        StdOut   = $stdout
        StdErr   = $stderr
        Seconds  = [Math]::Round($watch.Elapsed.TotalSeconds, 3)
    }
}

function Get-Executable {
    param([string]$Name)

    $command = Get-Command -Name $Name -CommandType Application -ErrorAction SilentlyContinue |
        Select-Object -First 1
    if ($command) { return $command.Source }
    return $Name
}

function Get-FirstLine {
    param([string]$Text)

    foreach ($line in ($Text -split "`r?`n")) {
        if ($line.Trim()) { return $line.Trim() }
    }
    return ''
}

function Get-Sha256Text {
    param([string]$Text)

    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $bytes = [System.Text.Encoding]::UTF8.GetBytes($Text)
        return ([System.BitConverter]::ToString($sha.ComputeHash($bytes)) -replace '-', '').ToLowerInvariant()
    } finally {
        $sha.Dispose()
    }
}

function Get-Median {
    param([double[]]$Values)

    if ($null -eq $Values -or $Values.Count -eq 0) { return $null }
    $sorted = @($Values | Sort-Object)
    $count = $sorted.Count
    if ($count % 2 -eq 1) {
        return [Math]::Round([double]$sorted[[int][Math]::Floor($count / 2)], 3)
    }
    $left = [double]$sorted[[int]($count / 2 - 1)]
    $right = [double]$sorted[[int]($count / 2)]
    return [Math]::Round(($left + $right) / 2, 3)
}

# 同一批测试在 baseline / candidate 两棵树上各自的耗时比的中位数。
# 只取两边都有、且较大者 >= 0.2s 的测试，滤掉计时噪声。
function Get-PerTestRatioMedian {
    param([hashtable]$Baseline, [hashtable]$Candidate)

    if ($null -eq $Baseline -or $null -eq $Candidate) { return $null }
    $ratios = @()
    foreach ($name in $Baseline.Keys) {
        if (-not $Candidate.ContainsKey($name)) { continue }
        $baseSeconds = [double]$Baseline[$name]
        $candSeconds = [double]$Candidate[$name]
        if ($baseSeconds -le 0 -or $candSeconds -le 0) { continue }
        if ([Math]::Max($baseSeconds, $candSeconds) -lt 0.2) { continue }
        $ratios += ($candSeconds / $baseSeconds)
    }
    if ($ratios.Count -eq 0) { return $null }
    return Get-Median -Values ([double[]]$ratios)
}

# 读 testall 写下的耗时表：{ "TestName": 0.35, ... }
# 返回 { sum, count, top, values, file, lastWrite }；文件不存在、读不出来或解析不了时返回 $null。
function Get-TestTimes {
    param([string]$Path)

    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { return $null }

    $raw = ''
    try {
        $raw = [IO.File]::ReadAllText($Path, (New-Object System.Text.UTF8Encoding($false)))
    } catch {
        Write-Warning "读不出耗时文件 $Path：$($_.Exception.Message)"
        return $null
    }
    if ([string]::IsNullOrWhiteSpace($raw)) { return $null }

    $parsed = $null
    try {
        $parsed = ConvertFrom-Json -InputObject $raw
    } catch {
        Write-Warning "耗时文件不是合法 JSON，已跳过 $Path：$($_.Exception.Message)"
        return $null
    }
    if ($null -eq $parsed) { return $null }

    $items = New-Object System.Collections.ArrayList
    $values = @{}
    $sum = 0.0
    foreach ($property in $parsed.PSObject.Properties) {
        $seconds = 0.0
        try {
            $seconds = [double]$property.Value
        } catch {
            continue
        }
        if ($seconds -lt 0) { continue }
        $seconds = [Math]::Round($seconds, 3)
        $sum += $seconds
        $values[[string]$property.Name] = $seconds
        [void]$items.Add([pscustomobject]@{ name = [string]$property.Name; seconds = $seconds })
    }
    if ($items.Count -eq 0) { return $null }

    $top = @($items |
        Sort-Object -Property @{ Expression = { $_.seconds }; Descending = $true } |
        Select-Object -First 40)

    $lastWrite = ''
    try {
        $lastWrite = (Get-Item -LiteralPath $Path).LastWriteTime.ToString('o')
    } catch {
        $lastWrite = ''
    }

    return [ordered]@{
        sum       = [Math]::Round($sum, 3)
        count     = $items.Count
        top       = @($top | ForEach-Object { [ordered]@{ name = $_.name; seconds = $_.seconds } })
        values    = $values
        file      = $Path
        lastWrite = $lastWrite
    }
}

function Get-SerializableTimes {
    param($Snapshot)

    if ($null -eq $Snapshot) { return $null }
    return [ordered]@{
        sum       = $Snapshot.sum
        count     = $Snapshot.count
        top       = $Snapshot.top
        file      = $Snapshot.file
        lastWrite = $Snapshot.lastWrite
    }
}

function Get-LayerCommand {
    param([string]$Layer, $Shard)

    switch ($Layer) {
        'quick' {
            if ($null -eq $Shard) {
                return @{ Args = @('run', './internal/tools/testall', '-quick') }
            }
            # 分片也要带 -quick，否则会跑成全套
            return @{ Args = @('run', './internal/tools/testall', '-quick', '-n', [string]$Shard) }
        }
        'full' {
            return @{ Args = @('run', './internal/tools/testall') }
        }
        'race-subpkg' {
            return @{ Args = @('test', '-race', '-count=1', '-short', './internal/...') }
        }
    }
}

function Show-OutputTail {
    param([string]$Text, [int]$Lines = 40)

    $tail = @(Get-OutputTail -Text $Text -Lines $Lines)
    if ($tail.Count -eq 0) {
        Write-Host '    （没有输出）'
        return
    }
    foreach ($line in $tail) {
        Write-Host ('    | ' + $line)
    }
}

# 输出末尾若干行非空内容；failureTail 与失败时的屏幕输出共用同一口径。
function Get-OutputTail {
    param([string]$Text, [int]$Lines = 40)

    $all = @($Text -split "`r?`n" | Where-Object { $_.Trim() })
    if ($all.Count -eq 0) { return @() }
    $start = [Math]::Max(0, $all.Count - $Lines)
    return @($all[$start..($all.Count - 1)])
}

# netstat 里 TIME_WAIT 的行数。取不到 netstat 时返回 $null；只记录压力，不参与判断。
function Get-TimeWaitCount {
    param([string]$NetstatExe)

    $result = Invoke-Native -FilePath $NetstatExe -Arguments @('-ano')
    if ($result.ExitCode -ne 0) { return $null }
    return @($result.StdOut -split "`r?`n" | Where-Object { $_ -match 'TIME_WAIT' }).Count
}

# 该层耗时表当前的合计；该层没有表（race-subpkg）或表还不存在时返回 $null。
function Get-TimesSum {
    param([string]$Layer)

    if (-not $TimesFiles.Contains($Layer)) { return $null }
    $snapshot = Get-TestTimes -Path $TimesFiles[$Layer]
    if ($null -eq $snapshot) { return $null }
    return [Math]::Round([double]$snapshot.sum, 3)
}

# 整机 CPU 负载（百分比）。CIM 不可用时返回 $null。
function Get-CpuLoad {
    try {
        $sample = Get-CimInstance -ClassName Win32_PerfFormattedData_PerfOS_Processor `
            -Filter "Name='_Total'" -ErrorAction Stop
        if ($null -eq $sample) { return $null }
        return [int]$sample.PercentProcessorTime
    } catch {
        return $null
    }
}

# 热区温度（摄氏度，取最热的区）。台式机/虚拟机常常取不到，返回 $null。
function Get-TemperatureC {
    try {
        $zones = @(Get-CimInstance -Namespace 'root/WMI' -ClassName MSAcpi_ThermalZoneTemperature -ErrorAction Stop)
        if ($zones.Count -eq 0) { return $null }
        $celsius = @($zones | ForEach-Object { ($_.CurrentTemperature / 10.0) - 273.15 })
        return [Math]::Round(($celsius | Measure-Object -Maximum).Maximum, 1)
    } catch {
        return $null
    }
}

function Resolve-RepoRoot {
    param([string]$Path)

    if ([string]::IsNullOrWhiteSpace($Path)) {
        $Path = (Join-Path $PSScriptRoot '..')
    }
    $full = [IO.Path]::GetFullPath($Path)
    if (-not (Test-Path -LiteralPath (Join-Path $full 'go.mod') -PathType Leaf)) {
        throw "仓库根下找不到 go.mod：$full"
    }
    return $full
}

# 一棵树的 git 现场：commit / branch / dirty 文件数 / 已跟踪改动内容的 SHA256。
# diff 必须相对 HEAD（git diff HEAD），这样已暂存与未暂存的改动都会进入指纹；
# 只跑 git diff 会漏掉已 git add 的候选改动，让两棵不同的树指纹相同。
function Get-GitInfo {
    param([string]$RootPath, [string]$GitExe)

    $commit = ''
    $result = Invoke-Native -FilePath $GitExe -Arguments @('-C', $RootPath, 'rev-parse', 'HEAD')
    if ($result.ExitCode -eq 0) { $commit = Get-FirstLine $result.StdOut }

    $branch = ''
    $result = Invoke-Native -FilePath $GitExe -Arguments @('-C', $RootPath, 'rev-parse', '--abbrev-ref', 'HEAD')
    if ($result.ExitCode -eq 0) { $branch = Get-FirstLine $result.StdOut }

    $dirty = 0
    $result = Invoke-Native -FilePath $GitExe -Arguments @('-C', $RootPath, 'status', '--porcelain')
    if ($result.ExitCode -eq 0) {
        $dirty = @($result.StdOut -split "`r?`n" | Where-Object { $_.Trim() }).Count
    }

    $diffSha256 = ''
    $result = Invoke-Native -FilePath $GitExe -Arguments @('-C', $RootPath, 'diff', 'HEAD')
    if ($result.ExitCode -eq 0) { $diffSha256 = Get-Sha256Text $result.StdOut }

    return [ordered]@{
        commit     = $commit
        branch     = $branch
        dirty      = [int]$dirty
        diffSha256 = $diffSha256
    }
}

# ---- 参数校验 ----
$LayerList = @()
foreach ($piece in ($Layers -split ',')) {
    $name = $piece.Trim()
    if (-not $name) { continue }
    if ($name -notin $KnownLayers) {
        throw "不认识的层名「$name」，可选：$($KnownLayers -join '、')"
    }
    if ($LayerList -notcontains $name) { $LayerList += $name }
}
if ($LayerList.Count -eq 0) {
    throw "-Layers 没有指定任何层，可选：$($KnownLayers -join '、')"
}

$ShardList = @()
if (-not [string]::IsNullOrWhiteSpace($QuickShards)) {
    foreach ($piece in ($QuickShards -split ',')) {
        $text = $piece.Trim()
        if (-not $text) { continue }
        $shard = 0
        if (-not [int]::TryParse($text, [ref]$shard) -or $shard -lt 1) {
            throw "-QuickShards 里的分片数不是正整数：「$text」"
        }
        if ($ShardList -notcontains $shard) { $ShardList += $shard }
    }
    if (($ShardList.Count -gt 0) -and ($LayerList -notcontains 'quick')) {
        throw '-QuickShards 只对 quick 层生效，-Layers 里要有 quick'
    }
}

$AbMode = -not [string]::IsNullOrWhiteSpace($AbRoot)
if ($AbMode) {
    if ($Runs -lt 3) {
        throw '-AbRoot 交错 A/B 至少 3 轮（-Runs 3），单轮不做结论'
    }
    if ($ShardList.Count -gt 0) {
        throw '-AbRoot 模式下不能用 -QuickShards：分片扫描只跑主根，会污染 A/B 对比'
    }
}

$RootSpecs = @()
$PrimaryRoot = Resolve-RepoRoot -Path $Root
if ([string]::IsNullOrWhiteSpace($RootName)) {
    if ($AbMode) { $RootName = 'candidate' } else { $RootName = 'working' }
}
$RootSpecs += [pscustomobject]@{ Name = $RootName; Path = $PrimaryRoot }
if ($AbMode) {
    $AbPath = Resolve-RepoRoot -Path $AbRoot
    if ([string]::IsNullOrWhiteSpace($AbName)) { $AbName = 'baseline' }
    if ($AbName -eq $RootName) {
        throw "-AbName 与 -RootName 不能相同（都是「$AbName」）"
    }
    $RootSpecs += [pscustomobject]@{ Name = $AbName; Path = $AbPath }
}

# 相对路径按主仓库根算，脚本自己的产物不落到调用者的工作目录
if ([IO.Path]::IsPathRooted($Out)) {
    $OutPath = [IO.Path]::GetFullPath($Out)
} else {
    $OutPath = [IO.Path]::GetFullPath((Join-Path $PrimaryRoot $Out))
}
$OutDirectory = [IO.Path]::GetDirectoryName($OutPath)
if ($OutDirectory -and -not (Test-Path -LiteralPath $OutDirectory -PathType Container)) {
    New-Item -ItemType Directory -Force -Path $OutDirectory | Out-Null
}

$GoExe = Get-Executable 'go'
$GitExe = Get-Executable 'git'
$GccExe = Get-Executable 'gcc'
$NetstatExe = Get-Executable 'netstat'

$RunsOut = New-Object System.Collections.ArrayList
$DisplayRows = New-Object System.Collections.ArrayList
$TimesRuns = New-Object System.Collections.ArrayList
$TimesDefault = @{}
$TimesByRun = @{}
$TimesWarned = @{}
$Failed = $false

# ---- 固定耗时表种子（-PinTimes） ----
# testall 用上一轮的逐测试耗时做 LPT 分片；A/B 时两棵树共用一份会被每轮改写的表，
# 先跑的一棵可能拿着 quick 表跑 full（重测试记 0），造成与代码无关的假差异。
# -PinTimes 在开跑前把 quick / full 两张表各存一份，之后每轮开始前写回同一份。
$SeedTimes = @{}
if ($PinTimes) {
    foreach ($layer in @('quick', 'full')) {
        if ($LayerList -notcontains $layer) { continue }
        if (-not $TimesFiles.Contains($layer)) {
            throw "-PinTimes 需要 $layer 耗时表，但取不到用户缓存目录"
        }
        $path = $TimesFiles[$layer]
        if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
            throw "-PinTimes 需要 $layer 耗时表 $path，但它不存在；先跑一次 $layer 层预热"
        }
        $raw = [IO.File]::ReadAllText($path, (New-Object System.Text.UTF8Encoding($false)))
        $snapshot = Get-TestTimes -Path $path
        if ($null -eq $snapshot) {
            throw "-PinTimes 读不出 $layer 耗时表 $path"
        }
        $SeedTimes[$layer] = [ordered]@{
            file   = $path
            text   = $raw
            sha256 = Get-Sha256Text $raw
            count  = $snapshot.count
            sum    = $snapshot.sum
        }
    }
}

# ---- 机器与仓库信息（都在 Stopwatch 之外） ----
$Cpu = [Environment]::ProcessorCount
$Created = (Get-Date).ToString('o')
$CpuLoadStart = Get-CpuLoad
$TemperatureStart = Get-TemperatureC

$goVersion = ''
$goVersionResult = Invoke-Native -FilePath $GoExe -Arguments @('version')
if ($goVersionResult.ExitCode -eq 0) { $goVersion = Get-FirstLine $goVersionResult.StdOut }

# GOOS / GOARCH / CGO_ENABLED 没有单独的 JSON 字段，并进 machine.go 这一行记录
$goEnvironment = ''
$goEnvironmentResult = Invoke-Native -FilePath $GoExe -Arguments @('env', 'GOOS', 'GOARCH', 'CGO_ENABLED')
if ($goEnvironmentResult.ExitCode -eq 0) {
    $environmentLines = @($goEnvironmentResult.StdOut -split "`r?`n" | Where-Object { $_.Trim() })
    if ($environmentLines.Count -ge 3) {
        $goEnvironment = 'GOOS={0} GOARCH={1} CGO_ENABLED={2}' -f $environmentLines[0].Trim(), $environmentLines[1].Trim(), $environmentLines[2].Trim()
    }
}
$GoField = $goVersion
if ($goEnvironment) {
    if ($GoField) { $GoField = $GoField + '; ' + $goEnvironment } else { $GoField = $goEnvironment }
}

$GccLine = ''
$gccResult = Invoke-Native -FilePath $GccExe -Arguments @('--version')
if ($gccResult.ExitCode -eq 0) { $GccLine = Get-FirstLine $gccResult.StdOut }

$RootsOut = @()
foreach ($spec in $RootSpecs) {
    $gitInfo = Get-GitInfo -RootPath $spec.Path -GitExe $GitExe
    $RootsOut += [ordered]@{
        name = $spec.Name
        path = $spec.Path
        git  = $gitInfo
    }
}

# ---- 执行计划：每层 Runs 轮；A/B 时逐轮交错并交换先后 ----
$Plan = @()
foreach ($layer in $LayerList) {
    for ($run = 1; $run -le $Runs; $run++) {
        if ($AbMode) {
            $order = @(0, 1)
            if ($run % 2 -eq 0) { $order = @(1, 0) }
            foreach ($index in $order) {
                $Plan += [pscustomobject]@{
                    Layer     = $layer
                    Shard     = $null
                    RunIndex  = $run
                    RootIndex = $index
                }
            }
        } else {
            $Plan += [pscustomobject]@{
                Layer     = $layer
                Shard     = $null
                RunIndex  = $run
                RootIndex = 0
            }
        }
    }
    if ($layer -eq 'quick' -and -not $AbMode) {
        foreach ($shard in $ShardList) {
            $Plan += [pscustomobject]@{
                Layer     = 'quick'
                Shard     = $shard
                RunIndex  = 1
                RootIndex = 0
            }
        }
    }
}

Write-Host ''
Write-Host "label    $Label"
Write-Host "script   v$ScriptVersion  sha256=$ScriptSha256"
foreach ($rootInfo in $RootsOut) {
    $git = $rootInfo.git
    $diffShort = ''
    if ($git.diffSha256) { $diffShort = $git.diffSha256.Substring(0, [Math]::Min(12, $git.diffSha256.Length)) }
    Write-Host ("root     {0}  {1}  {2} @ {3}（dirty {4}，diff {5}）" -f $rootInfo.name, $rootInfo.path, $git.branch, $git.commit, $git.dirty, $diffShort)
}
Write-Host "machine  cpu=$Cpu  $GoField"
Write-Host "现场     CPU 负载 $CpuLoadStart%，热区温度 $TemperatureStart°C"
foreach ($layer in $SeedTimes.Keys) {
    $seed = $SeedTimes[$layer]
    $seedShort = $seed.sha256.Substring(0, [Math]::Min(12, $seed.sha256.Length))
    Write-Host ("seed     {0}  {1} 条，sum {2}s，sha256={3}" -f $layer, $seed.count, $seed.sum, $seedShort)
}
Write-Host "计划     $($Plan.Count) 次量测"
Write-Host ''

$stepIndex = 0
foreach ($step in $Plan) {
    $stepIndex++
    $layer = $step.Layer
    $shard = $step.Shard
    $runIndex = $step.RunIndex
    $rootSpec = $RootSpecs[$step.RootIndex]
    $rootPath = $rootSpec.Path

    $title = $layer
    if ($null -ne $shard) { $title = "$layer -n $shard" }
    Write-Host "[$stepIndex/$($Plan.Count)] $($rootSpec.Name) $title 第 $runIndex 轮"

    $command = Get-LayerCommand -Layer $layer -Shard $shard

    # -PinTimes：每轮开始前把种子写回，保证两棵树的分片输入完全相同。
    $seedForRun = $null
    if ($SeedTimes.ContainsKey($layer)) {
        $seedForRun = $SeedTimes[$layer]
        [IO.File]::WriteAllText($seedForRun.file, $seedForRun.text, (New-Object System.Text.UTF8Encoding($false)))
    }
    $seedSha256 = $null
    if ($null -ne $seedForRun) { $seedSha256 = $seedForRun.sha256 }

    # 端口池压力、耗时表合计、CPU 负载与温度都在 Stopwatch 之外，不影响 seconds。
    $timeWaitBefore = Get-TimeWaitCount -NetstatExe $NetstatExe
    $timesSumBefore = Get-TimesSum -Layer $layer
    $cpuLoadBefore = Get-CpuLoad
    $temperatureBefore = Get-TemperatureC

    $savedCgoEnabled = $env:CGO_ENABLED
    try {
        # -race 需要 cgo；testall 的 -race 自己也这样设。这里把环境定死，
        # 免得调用方 shell 里带着 CGO_ENABLED=0 时竞态层必失败。
        if ($layer -eq 'race-subpkg') { $env:CGO_ENABLED = '1' }
        $result = Invoke-Native -FilePath $GoExe -Arguments $command.Args -WorkingDirectory $rootPath
    } finally {
        if ($null -eq $savedCgoEnabled) {
            Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
        } else {
            $env:CGO_ENABLED = $savedCgoEnabled
        }
    }

    $timeWaitAfter = Get-TimeWaitCount -NetstatExe $NetstatExe
    $timesSumAfter = Get-TimesSum -Layer $layer
    $cpuLoadAfter = Get-CpuLoad
    $temperatureAfter = Get-TemperatureC
    $failureTail = @(Get-OutputTail -Text ($result.StdOut + "`n" + $result.StdErr) -Lines 40)

    $exitCode = [int]$result.ExitCode
    $status = 'ok'
    if ($exitCode -ne 0) { $status = 'FAIL' }

    $tests = 0
    $shards = 0
    $slowestShard = 0.0
    $summarySeconds = $null
    $timingSource = 'wall'

    if ($layer -ne 'race-subpkg') {
        $match = [regex]::Matches($result.StdOut, $SummaryPattern) | Select-Object -Last 1
        if ($null -ne $match) {
            if ($match.Groups[1].Value -eq 'FAIL') { $status = 'FAIL' }
            $tests = [int]$match.Groups[3].Value
            $shards = [int]$match.Groups[4].Value
            $slowestShard = [Math]::Round([double]$match.Groups[5].Value, 3)
            $summarySeconds = [Math]::Round([double]$match.Groups[6].Value, 3)
            $timingSource = 'summary'
        } else {
            Write-Warning "$title 的输出里没有 testall 汇总行"
        }
    }

    # 汇总行的「总计」和仓库口径一致；没有汇总行（race）时用 Stopwatch 墙钟
    $seconds = $result.Seconds
    if ($null -ne $summarySeconds) { $seconds = $summarySeconds }

    $shardValue = $null
    if ($null -ne $shard) { $shardValue = [int]$shard }

    # 本轮写出的耗时表：快照留在这一轮名下；只有默认分片数的轮进顶层 times。
    $timesSnapshot = $null
    $hasTimesFile = ($layer -eq 'quick' -or $layer -eq 'full') -and $TimesFiles.Contains($layer)
    if ($hasTimesFile) {
        $timesPath = $TimesFiles[$layer]
        $timesSnapshot = Get-TestTimes -Path $timesPath
        if (-not (Test-Path -LiteralPath $timesPath -PathType Leaf)) {
            if (-not $TimesWarned.ContainsKey($timesPath)) {
                Write-Warning "没有 $timesPath，跳过"
                $TimesWarned[$timesPath] = $true
            }
        }
        if ($null -ne $timesSnapshot) {
            [void]$TimesRuns.Add([ordered]@{
                root      = $rootSpec.Name
                layer     = $layer
                shard     = $shardValue
                run       = $runIndex
                file      = $timesSnapshot.file
                lastWrite = $timesSnapshot.lastWrite
                sum       = $timesSnapshot.sum
                count     = $timesSnapshot.count
                top       = $timesSnapshot.top
            })
            if ($null -eq $shard) {
                if (-not $TimesDefault.ContainsKey($rootSpec.Name)) { $TimesDefault[$rootSpec.Name] = @{} }
                $TimesDefault[$rootSpec.Name][$layer] = $timesSnapshot
                $TimesByRun["$($rootSpec.Name)|$layer|$runIndex"] = $timesSnapshot.values
            }
        }
    }

    $timesLastWrite = $null
    if ($null -ne $timesSnapshot) { $timesLastWrite = $timesSnapshot.lastWrite }
    $timesFileForRun = $null
    if ($hasTimesFile) { $timesFileForRun = $TimesFiles[$layer] }

    [void]$RunsOut.Add([ordered]@{
        root              = $rootSpec.Name
        layer             = $layer
        shard             = $shardValue
        run               = $runIndex
        seconds           = $seconds
        status            = $status
        tests             = $tests
        shards            = $shards
        slowestShard      = $slowestShard
        exitCode          = $exitCode
        failureTail       = $failureTail
        timeWaitBefore    = $timeWaitBefore
        timeWaitAfter     = $timeWaitAfter
        timesSumBefore    = $timesSumBefore
        timesSumAfter     = $timesSumAfter
        cpuLoadBefore     = $cpuLoadBefore
        cpuLoadAfter      = $cpuLoadAfter
        temperatureBefore = $temperatureBefore
        temperatureAfter  = $temperatureAfter
        timesFile         = $timesFileForRun
        timesLastWrite    = $timesLastWrite
        timesSeedSha256   = $seedSha256
    })

    $shardText = '-'
    if ($null -ne $shard) { $shardText = [string]$shard }
    [void]$DisplayRows.Add([pscustomobject]@{
        Root    = $rootSpec.Name
        Layer   = $layer
        Shard   = $shardText
        Run     = $runIndex
        Seconds = $seconds
        From    = $timingSource
        Wall    = $result.Seconds
        Status  = $status
        Tests   = $tests
        Procs   = $shards
        Slowest = $slowestShard
        Exit    = $exitCode
    })

    Write-Host "    $status  秒=$seconds  墙钟=$($result.Seconds)  退出码=$exitCode"
    Write-Host "    TIME_WAIT $timeWaitBefore → $timeWaitAfter；耗时表 sum $timesSumBefore → $timesSumAfter；CPU $cpuLoadBefore% → $cpuLoadAfter%；温度 $temperatureBefore°C → $temperatureAfter°C"
    if ($null -ne $timesSnapshot) {
        Write-Host "    耗时表 $($timesSnapshot.file)（$($timesSnapshot.count) 条，$($timesSnapshot.sum)s，写于 $($timesSnapshot.lastWrite)）"
    }

    if ($exitCode -ne 0) {
        $Failed = $true
        Write-Host '    输出末尾：'
        Show-OutputTail ($result.StdOut + "`n" + $result.StdErr)
    }
}

# ---- A/B 汇总（逐层：中位数、配对墙钟比、逐测试漂移比） ----
$Ab = $null
if ($AbMode) {
    $candidate = $RootSpecs[0].Name
    $baseline = $RootSpecs[1].Name
    $layerResults = [ordered]@{}
    foreach ($layer in $LayerList) {
        $candidateRuns = @($RunsOut | Where-Object { $_.root -eq $candidate -and $_.layer -eq $layer -and $null -eq $_.shard })
        $baselineRuns = @($RunsOut | Where-Object { $_.root -eq $baseline -and $_.layer -eq $layer -and $null -eq $_.shard })
        if ($candidateRuns.Count -eq 0 -or $baselineRuns.Count -eq 0) { continue }

        $wallRatios = @()
        $perTestRatios = @()
        $validCandidateSeconds = @()
        $validBaselineSeconds = @()
        for ($run = 1; $run -le $Runs; $run++) {
            $candidateRun = $candidateRuns | Where-Object { $_.run -eq $run } | Select-Object -First 1
            $baselineRun = $baselineRuns | Where-Object { $_.run -eq $run } | Select-Object -First 1
            if ($null -eq $candidateRun -or $null -eq $baselineRun) { continue }
            # 只有两边都成功（status=ok、exitCode=0）的配对轮才进入中位数与比值：
            # 失败轮可能根本没跑到测试，且会留下旧的耗时表，算进去会伪造加速。
            if ($candidateRun.status -ne 'ok' -or $baselineRun.status -ne 'ok') { continue }
            if ($candidateRun.exitCode -ne 0 -or $baselineRun.exitCode -ne 0) { continue }

            $validCandidateSeconds += [double]$candidateRun.seconds
            $validBaselineSeconds += [double]$baselineRun.seconds
            if ($baselineRun.seconds -gt 0) {
                $wallRatios += ([double]$candidateRun.seconds / [double]$baselineRun.seconds)
            }
            $candidateTimes = $TimesByRun["$candidate|$layer|$run"]
            $baselineTimes = $TimesByRun["$baseline|$layer|$run"]
            $perTest = Get-PerTestRatioMedian -Baseline $baselineTimes -Candidate $candidateTimes
            if ($null -ne $perTest) { $perTestRatios += $perTest }
        }

        if ($validCandidateSeconds.Count -lt 2) {
            $layerResults[$layer] = [ordered]@{
                withheld                           = $true
                reason                             = "成功配对 $($validCandidateSeconds.Count) 轮，少于 2 轮，不出 A/B 结论"
                validPairs                         = $validCandidateSeconds.Count
                totalPairs                         = $Runs
                candidateMedianSeconds             = $null
                baselineMedianSeconds              = $null
                candidateOverBaselineMedian        = $null
                perTestCandidateOverBaselineMedian = $null
                perTestRatiosByRound               = @()
                note                               = '只统计两边都成功（status=ok、exitCode=0）的配对轮；成功配对不足 2 轮时不出结论。'
            }
            continue
        }

        $candidateMedian = Get-Median -Values ([double[]]$validCandidateSeconds)
        $baselineMedian = Get-Median -Values ([double[]]$validBaselineSeconds)
        $layerResults[$layer] = [ordered]@{
            withheld                           = $false
            validPairs                         = $validCandidateSeconds.Count
            totalPairs                         = $Runs
            candidateMedianSeconds             = $candidateMedian
            baselineMedianSeconds              = $baselineMedian
            candidateOverBaselineMedian        = Get-Median -Values ([double[]]$wallRatios)
            perTestCandidateOverBaselineMedian = Get-Median -Values ([double[]]$perTestRatios)
            perTestRatiosByRound               = @($perTestRatios)
            note                               = '比值 = candidate / baseline；< 1 表示 candidate 更快。只统计两边都成功的配对轮；perTest 用两边同一批测试的逐测试耗时比中位数，作机器漂移基准。'
        }
    }
    $Ab = [ordered]@{
        rounds = $Runs
        order  = '逐轮交错；奇数轮先 candidate 后 baseline，偶数轮相反'
        layers = $layerResults
    }
}

# ---- 写 JSON ----
$TimesDefaultOut = [ordered]@{}
foreach ($spec in $RootSpecs) {
    $perRoot = [ordered]@{}
    if ($TimesDefault.ContainsKey($spec.Name)) {
        foreach ($layer in @('quick', 'full')) {
            if ($TimesDefault[$spec.Name].ContainsKey($layer)) {
                $perRoot[$layer] = Get-SerializableTimes -Snapshot $TimesDefault[$spec.Name][$layer]
            }
        }
    }
    $TimesDefaultOut[$spec.Name] = $perRoot
}

$SeedsOut = [ordered]@{}
foreach ($layer in $SeedTimes.Keys) {
    $seed = $SeedTimes[$layer]
    $SeedsOut[$layer] = [ordered]@{
        file   = $seed.file
        sha256 = $seed.sha256
        count  = $seed.count
        sum    = $seed.sum
    }
}

$document = [ordered]@{
    label   = $Label
    created = $Created
    script  = [ordered]@{
        version = $ScriptVersion
        sha256  = $ScriptSha256
    }
    args    = [ordered]@{
        layers      = @($LayerList)
        runs        = $Runs
        quickShards = @($ShardList)
        abMode      = $AbMode
        pinTimes    = [bool]$PinTimes
    }
    roots   = @($RootsOut)
    # 兼容只读顶层 git 的旧摘要工具：主根即 roots[0]，两边内容完全一致。
    git     = $RootsOut[0].git
    machine = [ordered]@{
        cpu              = [int]$Cpu
        go               = $GoField
        gcc              = $GccLine
        cpuLoadStart     = $CpuLoadStart
        temperatureStart = $TemperatureStart
    }
    seeds     = $SeedsOut
    runs      = @($RunsOut.ToArray())
    times     = $TimesDefaultOut
    timesRuns = @($TimesRuns.ToArray())
    ab        = $Ab
}

$jsonText = ConvertTo-Json -InputObject $document -Depth 10
$jsonText = $jsonText -replace "`r`n", "`n"
[System.IO.File]::WriteAllText($OutPath, $jsonText, (New-Object System.Text.UTF8Encoding($false)))

# 写出来的东西必须能被 ConvertFrom-Json 读回
$written = [IO.File]::ReadAllText($OutPath, (New-Object System.Text.UTF8Encoding($false)))
$check = ConvertFrom-Json -InputObject $written
if ($null -eq $check -or $null -eq $check.runs) {
    throw "写出的 JSON 读不回来：$OutPath"
}

# ---- 人读汇总表 ----
$GccDisplay = $GccLine
if (-not $GccDisplay) { $GccDisplay = '（没找到）' }

Write-Host ''
Write-Host "label    $Label"
Write-Host "created  $Created"
Write-Host "script   v$ScriptVersion  sha256=$ScriptSha256"
foreach ($rootInfo in $RootsOut) {
    $git = $rootInfo.git
    $diffShort = ''
    if ($git.diffSha256) { $diffShort = $git.diffSha256.Substring(0, [Math]::Min(12, $git.diffSha256.Length)) }
    Write-Host ("root     {0}  {1}  {2} @ {3}（dirty {4}，diff {5}）" -f $rootInfo.name, $rootInfo.path, $git.branch, $git.commit, $git.dirty, $diffShort)
}
Write-Host "machine  cpu=$Cpu  $GoField"
Write-Host "gcc      $GccDisplay"
Write-Host "json     $OutPath"
Write-Host ''
Write-Host '秒 = From 为 summary 时取 testall 汇总行的「总计」，否则是 Stopwatch 墙钟。'
Write-Host '墙钟 = 整条命令的 Stopwatch 墙钟秒。'
Write-Host ''
Write-Host ($DisplayRows | Format-Table -AutoSize | Out-String -Width 240)
foreach ($rootItem in $RootsOut) {
    if (-not $TimesDefaultOut.Contains($rootItem.name)) { continue }
    foreach ($layer in $TimesDefaultOut[$rootItem.name].Keys) {
        $snapshot = $TimesDefaultOut[$rootItem.name][$layer]
        Write-Host "times[$($rootItem.name)][$layer]  count=$($snapshot.count)  sum=$($snapshot.sum)s  $($snapshot.file)"
    }
}
Write-Host '分片扫描的耗时表见 timesRuns（不进 times，避免和默认分片数的轮混用）。'

if ($null -ne $Ab) {
    Write-Host ''
    Write-Host 'A/B（中位数；比值 = candidate / baseline，< 1 表示 candidate 更快；只算两边都成功的配对轮）'
    foreach ($layer in $Ab.layers.Keys) {
        $row = $Ab.layers[$layer]
        if ($row.withheld) {
            Write-Host ("  {0}: 未出结论（{1}；成功配对 {2}/{3}）" -f `
                $layer, $row.reason, $row.validPairs, $row.totalPairs)
            continue
        }
        Write-Host ("  {0}: candidate {1}s  baseline {2}s  配对墙钟比 {3}  逐测试漂移比 {4}（成功配对 {5}/{6}）" -f `
            $layer, $row.candidateMedianSeconds, $row.baselineMedianSeconds, `
            $row.candidateOverBaselineMedian, $row.perTestCandidateOverBaselineMedian, `
            $row.validPairs, $row.totalPairs)
    }
}

Write-Host ''
if ($Failed) {
    Write-Host "失败：至少一次量测退出码非 0；JSON 已写到 $OutPath"
    exit 1
}
Write-Host "完成：JSON 已写到 $OutPath"
exit 0
