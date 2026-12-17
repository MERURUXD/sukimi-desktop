<#
.SYNOPSIS
  Measure test timings by layer, with interleaved A/B runs and drift checks.

.DESCRIPTION
  Repeats each selected test layer and records stopwatch wall time and
  the testall summary. Runs the quick layer once more for each shard
  count passed to -QuickShards. Writes a JSON report and prints a summary.

  Commands by layer:
    quick        go run ./internal/tools/testall -quick
    full         go run ./internal/tools/testall
    race-subpkg  go test -race -count=1 -short <./internal/... packages except internal/app>

  A/B comparison (-Root and -AbRoot):
    Each layer alternates candidate-first on odd rounds and baseline-first on
    even rounds to spread machine drift across both trees. Use -Runs 3 or more
    and compare medians rather than individual rounds. Do not use -QuickShards
    in this mode: the sweep would run only on the candidate.

    For each round, the median timing ratio for same-name tests helps identify
    machine drift when the test set has not changed. The per-layer report also
    lists matchedTests, candidateOnlyTests, baselineOnlyTests, and the sum of
    timings for each one-sided set. A test is matched when both cross-round
    medians are positive and at least one is 0.2 seconds or longer. The
    per-test ratio applies that cutoff per round, so its test set can differ.
    Use the one-sided lists to investigate tests that were split, renamed,
    added, or removed.

  Reproducibility:
    script.version and script.sha256 identify the script, which both trees
    share for a single invocation. For each tree, the report records the
    commit, dirty count, hash of staged and unstaged tracked changes
    (git diff HEAD), untracked files and their count, and a combined fingerprint.
    The untracked scan excludes machine-local paths such as .zcode/ and temp/.
    The top-level git entry mirrors roots[0].git for older summary readers.
    CPU load and thermal-zone readings are recorded when available.

  Fixed timings (-PinTimes, recommended for A/B):
    testall uses recent per-test timings to balance shards. When both trees
    share the cache, one run can change the inputs for the next run. For
    example, quick-layer timings do not measure heavy tests and can skew a full run.
    -PinTimes restores the same per-layer file before every round. Run each
    measured quick/full layer once first so its seed file exists. The seeds
    section records the file hash, count, and total duration.

  Timing files:
    The script reads test-times.json for full and test-times-quick.json for
    quick after each run. timesRuns records each snapshot; times contains only
    the default-shard runs, not the -QuickShards sweep.

  Outside the stopwatch window, each run also records:
    failureTail                      Last 40 nonempty lines of combined output.
    timeWaitBefore / timeWaitAfter   TIME_WAIT counts from netstat. This is
                                     context, not a cause of any failure.
    timesSumBefore / timesSumAfter   Timing file totals before and after a run.
                                     They match if a failed run did not update it.

  Keep the UTF-8 BOM so Windows PowerShell 5.1 can read the legacy Chinese
  summary format alongside the current English one.

.PARAMETER Runs
  Repetitions per layer. Defaults to 2; at least 3 with -AbRoot.

.PARAMETER Layers
  Comma-separated layers. Defaults to quick,full,race-subpkg.

.PARAMETER QuickShards
  Comma-separated shard counts for extra quick runs. Requires quick in
  -Layers. Cannot be combined with -AbRoot.

.PARAMETER PinTimes
  Restore the initial timing file for each measured quick/full layer before
  each round to keep the sharding inputs fixed.

.PARAMETER Root
  Repository root to measure. Defaults to this script's repository. Can be
  another Git worktree.

.PARAMETER AbRoot
  Second repository root for interleaved A/B comparison.

.PARAMETER RootName
  Name of -Root in JSON. Defaults to working, or candidate in A/B mode.

.PARAMETER AbName
  Name of -AbRoot in JSON. Defaults to baseline.

.PARAMETER Label
  Name for this measurement, for example baseline or candidate. Required
  unless running -SelfTest.

.PARAMETER Out
  JSON output path. Relative paths are resolved against -Root. Required
  unless running -SelfTest.

.PARAMETER SelfTest
  Check summary parsing, timing statistics, A/B attribution and withholding,
  and Git fingerprints. Does not run Go tests or write a measurement report.
  Prints the check count and exits with code 1 if any check fails.

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File scripts/Measure-TestSpeed.ps1 `
    -Runs 1 -Layers quick -Label smoke -Out temp/measure-smoke.json

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File scripts/Measure-TestSpeed.ps1 `
    -Runs 3 -Layers quick,full -Root . -AbRoot ../sukimi-head `
    -RootName optimized -AbName head -Label ab -Out temp/measure-ab.json

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File scripts/Measure-TestSpeed.ps1 -SelfTest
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

    [string]$Label,

    [string]$Out,

    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'

$ScriptVersion = 7
$ScriptSha256 = ''
try {
    $ScriptSha256 = (Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash.ToLowerInvariant()
} catch {
    Write-Warning "Could not compute the script SHA-256: $($_.Exception.Message)"
}

$KnownLayers = @('quick', 'full', 'race-subpkg')

# A/B runs can compare branches with either summary format. Keep the same
# capture groups for status, package, test count, workers, slowest and total.
$SummaryPattern = @(
    '(?m)^(ok|FAIL)[ \t]+(\S+)[ \t]+(\d+)[ \t]+(?:tests across|个测试分)[ \t]+(\d+)[ \t]+'
    '(?:workers(?: \(\d+ skipped\))?(?:; -run skipped tests outside the app package)?; slowest worker|'
    '个进程(?:（跳过 \d+ 个）)?(?:；-run 只作用于应用包，其余包未跑)?，最慢一份)[ \t]+'
    '([0-9]+(?:\.[0-9]+)?)s(?:; total|，总计)[ \t]+([0-9]+(?:\.[0-9]+)?)s[ \t\r]*$'
) -join ''

$TimesFiles = [ordered]@{}
if ($env:LOCALAPPDATA) {
    $cacheDirectory = Join-Path $env:LOCALAPPDATA 'sukimi-desktop'
    $TimesFiles['full'] = Join-Path $cacheDirectory 'test-times.json'
    $TimesFiles['quick'] = Join-Path $cacheDirectory 'test-times-quick.json'
} else {
    Write-Warning 'LOCALAPPDATA is not set; test timing files are unavailable'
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

# 文件内容的 SHA256（原样字节，不做换行转换）；读不到时返回 $null。
function Get-FileSha256 {
    param([string]$Path)

    $stream = $null
    $sha = $null
    try {
        $stream = [IO.File]::OpenRead($Path)
        $sha = [System.Security.Cryptography.SHA256]::Create()
        $bytes = $sha.ComputeHash($stream)
        return ([System.BitConverter]::ToString($bytes) -replace '-', '').ToLowerInvariant()
    } catch {
        return $null
    } finally {
        if ($null -ne $sha) { $sha.Dispose() }
        if ($null -ne $stream) { $stream.Dispose() }
    }
}

# 摘要里显示哈希的前缀；空哈希显示为空。
function Get-ShortHash {
    param([string]$Hash, [int]$Length = 12)

    if ([string]::IsNullOrEmpty($Hash)) { return '' }
    return $Hash.Substring(0, [Math]::Min($Length, $Hash.Length))
}

# 机器目录（代理运行状态、量测中间产物）里的文件与这台机器/这次运行有关，
# 不属于被测代码；放进指纹会让两棵树的对比无谓地不同。
function Test-MachinePath {
    param(
        [string]$Path,
        [string[]]$Directories = @('.zcode', 'temp')
    )

    $normalized = $Path -replace '\\', '/'
    foreach ($directory in $Directories) {
        if ($normalized.Equals($directory, [StringComparison]::OrdinalIgnoreCase)) { return $true }
        if ($normalized.StartsWith($directory + '/', [StringComparison]::OrdinalIgnoreCase)) { return $true }
    }
    return $false
}

# 列出未跟踪且未忽略的文件，按路径的序数顺序稳定排序（两棵树、各轮结果一致），
# 每个文件带内容 SHA256；返回 { entries, sha256 }，git ls-files 失败时返回 $null。
# sha256 只由排序后的「路径 + 内容哈希」拼成，机器目录不参与。
function Get-UntrackedFiles {
    param([string]$RootPath, [string]$GitExe)

    $result = Invoke-Native -FilePath $GitExe -Arguments @('-C', $RootPath, 'ls-files', '--others', '--exclude-standard', '-z')
    if ($result.ExitCode -ne 0) { return $null }

    $paths = New-Object System.Collections.ArrayList
    foreach ($piece in ($result.StdOut.Split([char]0))) {
        if ([string]::IsNullOrWhiteSpace($piece)) { continue }
        if (Test-MachinePath -Path $piece) { continue }
        [void]$paths.Add($piece)
    }
    $sorted = [string[]]$paths.ToArray()
    [Array]::Sort($sorted, [StringComparer]::Ordinal)

    $entries = @()
    $lines = New-Object System.Text.StringBuilder
    foreach ($relative in $sorted) {
        $full = [IO.Path]::Combine($RootPath, ($relative -replace '/', [IO.Path]::DirectorySeparatorChar))
        $bytes = -1
        try {
            $bytes = [long](Get-Item -LiteralPath $full -Force).Length
        } catch {
            $bytes = -1
        }
        $hash = Get-FileSha256 -Path $full
        if ($null -eq $hash) { $hash = '' }
        $entries += [ordered]@{
            path   = $relative
            bytes  = $bytes
            sha256 = [string]$hash
        }
        [void]$lines.Append($relative)
        [void]$lines.Append("`n")
        [void]$lines.Append([string]$hash)
        [void]$lines.Append("`n")
    }

    return [ordered]@{
        entries = @($entries)
        sha256  = Get-Sha256Text $lines.ToString()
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

# 跨成功配对轮按测试名取中位数（只统计 > 0 的轮次），并记下名字出现过：
# 返回 { medians = @{ name = seconds }, present = @{ name = $true } }。
# 「出现过但各轮都是 0s」与 Get-PerTestRatioMedian 跳过 <= 0 的口径一致，不算「仅一侧」，
# 否则四舍五入成 0.00s 的老测试会被误报成 candidate 新加。
function Get-TestNameMedians {
    param([hashtable[]]$Rounds)

    $collected = @{}
    $present = @{}
    foreach ($round in $Rounds) {
        if ($null -eq $round) { continue }
        foreach ($name in $round.Keys) {
            $present[$name] = $true
            $seconds = [double]$round[$name]
            if ($seconds -le 0) { continue }
            if (-not $collected.ContainsKey($name)) {
                $collected[$name] = New-Object System.Collections.ArrayList
            }
            [void]$collected[$name].Add($seconds)
        }
    }

    $medians = @{}
    foreach ($name in $collected.Keys) {
        $medians[$name] = Get-Median -Values ([double[]]$collected[$name].ToArray())
    }
    return [ordered]@{
        medians = $medians
        present = $present
    }
}

function Get-SortedTestNames {
    param([object[]]$Names)

    $sorted = [string[]]@($Names)
    [Array]::Sort($sorted, [StringComparer]::Ordinal)
    return $sorted
}

# 按测试名给两棵树的耗时归类，把「同名漂移」和「拆分 / 改名 / 新加」分开：
#   matchedTests        两边同名、两侧中位数都 > 0，且 max(candidate, baseline) >= 0.2s
#                       （与 Get-PerTestRatioMedian 的 0.2s 门槛方向一致：
#                        2.0s 降到 0.19s 这种大幅加速仍算同名，必须进 matched）；
#   candidateOnlyTests  只在 candidate 一侧出现且该侧中位数 >= 0.2s，baselineOnly 对称。
# 「出现」按名字算：另一侧出现过（哪怕各轮都是 0s）就不算仅一侧，与 perTest 跳过 <= 0 一致。
# 每个名字先跨配对轮取中位数，再归类；sum 只合计单侧测试的中位耗时。
# 拆分出的新测试若每个都 >= 0.2s，会进 candidateOnlyTests 与 candidateOnlySum，
# 不进 perTest 中位数——这就是 perTest 中位数对拆分家族不敏感的那部分。
# 注意样本口径：matched 用「跨轮中位数」判一次，perTest 用「每轮比值再取中位数」，
# 门槛相同但两侧轮次里某一侧为 0s 时，两者统计到的名字集合仍可能不同，不要当成严格同集。
# 两边都没有耗时表（或没有成功配对轮）时，列表为空、sum 为 $null，表示「没有数据」。
function Get-PerTestBreakdown {
    param([hashtable[]]$BaselineRounds, [hashtable[]]$CandidateRounds)

    $hasData = ($BaselineRounds.Count -gt 0) -and ($CandidateRounds.Count -gt 0)
    $baselineStats = [ordered]@{ medians = @{}; present = @{} }
    $candidateStats = [ordered]@{ medians = @{}; present = @{} }
    if ($hasData) {
        $baselineStats = Get-TestNameMedians -Rounds $BaselineRounds
        $candidateStats = Get-TestNameMedians -Rounds $CandidateRounds
    }
    $baselineMedians = $baselineStats.medians
    $candidateMedians = $candidateStats.medians
    $baselinePresent = $baselineStats.present
    $candidatePresent = $candidateStats.present

    $matched = New-Object System.Collections.ArrayList
    $candidateOnly = New-Object System.Collections.ArrayList
    $baselineOnly = New-Object System.Collections.ArrayList
    $candidateOnlySum = 0.0
    $baselineOnlySum = 0.0

    foreach ($name in $candidateMedians.Keys) {
        $candidateSeconds = [double]$candidateMedians[$name]
        $baselineSeconds = 0.0
        if ($baselineMedians.ContainsKey($name)) { $baselineSeconds = [double]$baselineMedians[$name] }
        if ($baselinePresent.ContainsKey($name) -and $baselineSeconds -gt 0) {
            # 两边同名且都测到过正耗时：口径与 Get-PerTestRatioMedian 一致，
            # 用较大者过 0.2s 门槛，避免把「2.0s 降到 0.19s」判成消失。
            if ([Math]::Max($candidateSeconds, $baselineSeconds) -lt 0.2) { continue }
            [void]$matched.Add($name)
            continue
        }
        if ($baselinePresent.ContainsKey($name)) {
            # 另一侧出现过、但各轮都是 0s：与 perTest 跳过 <= 0 一致，两侧都不算。
            continue
        }
        # 只在 candidate 一侧出现：该侧中位数 >= 0.2s 才算新加/拆分。
        if ($candidateSeconds -lt 0.2) { continue }
        [void]$candidateOnly.Add($name)
        $candidateOnlySum += $candidateSeconds
    }
    foreach ($name in $baselineMedians.Keys) {
        $baselineSeconds = [double]$baselineMedians[$name]
        if ($baselineSeconds -lt 0.2) { continue }
        if ($candidatePresent.ContainsKey($name)) { continue }
        [void]$baselineOnly.Add($name)
        $baselineOnlySum += $baselineSeconds
    }

    $candidateOnlySumValue = $null
    $baselineOnlySumValue = $null
    if ($hasData) {
        $candidateOnlySumValue = [Math]::Round($candidateOnlySum, 3)
        $baselineOnlySumValue = [Math]::Round($baselineOnlySum, 3)
    }

    return [ordered]@{
        matchedTests       = @(Get-SortedTestNames -Names $matched)
        candidateOnlyTests = @(Get-SortedTestNames -Names $candidateOnly)
        baselineOnlyTests  = @(Get-SortedTestNames -Names $baselineOnly)
        matchedCount       = [int]$matched.Count
        candidateOnlyCount = [int]$candidateOnly.Count
        baselineOnlyCount  = [int]$baselineOnly.Count
        candidateOnlySum   = $candidateOnlySumValue
        baselineOnlySum    = $baselineOnlySumValue
    }
}

# 一层 A/B 汇总：逐轮配对，只有两边都成功（status=ok、exitCode=0）的配对轮进入
# 中位数、墙钟比与逐测试统计；成功配对少于 2 轮时 withheld=true、统计字段置空。
# 抽成函数是为了让 -SelfTest 能直接断言配对过滤与 withheld 语义。
function Get-AbLayerResult {
    param(
        [object[]]$CandidateRuns = @(),
        [object[]]$BaselineRuns = @(),
        [hashtable]$TimesByRun = @{},
        [string]$CandidateName,
        [string]$BaselineName,
        [string]$Layer,
        [int]$Rounds
    )

    $wallRatios = @()
    $perTestRatios = @()
    $validCandidateSeconds = @()
    $validBaselineSeconds = @()
    $validCandidateRounds = @()
    $validBaselineRounds = @()
    for ($run = 1; $run -le $Rounds; $run++) {
        $candidateRun = $CandidateRuns | Where-Object { $_.run -eq $run } | Select-Object -First 1
        $baselineRun = $BaselineRuns | Where-Object { $_.run -eq $run } | Select-Object -First 1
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
        $candidateTimes = $TimesByRun["$CandidateName|$Layer|$run"]
        $baselineTimes = $TimesByRun["$BaselineName|$Layer|$run"]
        $perTest = Get-PerTestRatioMedian -Baseline $baselineTimes -Candidate $candidateTimes
        if ($null -ne $perTest) { $perTestRatios += $perTest }
        # 归因只在两边都有耗时表时进行：只有一侧的表会把另一侧全部误判成「仅一侧」。
        if ($null -ne $candidateTimes -and $null -ne $baselineTimes) {
            $validCandidateRounds += $candidateTimes
            $validBaselineRounds += $baselineTimes
        }
    }

    if ($validCandidateSeconds.Count -lt 2) {
        return [ordered]@{
            withheld                           = $true
            reason                             = "Fewer than 2 successful pairs ($($validCandidateSeconds.Count)); A/B results withheld"
            validPairs                         = $validCandidateSeconds.Count
            totalPairs                         = $Rounds
            candidateMedianSeconds             = $null
            baselineMedianSeconds              = $null
            candidateOverBaselineMedian        = $null
            perTestCandidateOverBaselineMedian = $null
            perTestRatiosByRound               = @()
            matchedTests                       = @()
            candidateOnlyTests                 = @()
            baselineOnlyTests                  = @()
            matchedCount                       = 0
            candidateOnlyCount                 = 0
            baselineOnlyCount                  = 0
            candidateOnlySum                   = $null
            baselineOnlySum                    = $null
            note                               = 'Only pairs where both runs succeeded (status=ok, exitCode=0) are included. Results are withheld with fewer than 2 successful pairs.'
        }
    }

    # 逐测试归因与 perTest 中位数互补：中位数只看同名测试，拆分/改名后的新名字在这里。
    $breakdown = Get-PerTestBreakdown -BaselineRounds $validBaselineRounds -CandidateRounds $validCandidateRounds
    return [ordered]@{
        withheld                           = $false
        validPairs                         = $validCandidateSeconds.Count
        totalPairs                         = $Rounds
        candidateMedianSeconds             = Get-Median -Values ([double[]]$validCandidateSeconds)
        baselineMedianSeconds              = Get-Median -Values ([double[]]$validBaselineSeconds)
        candidateOverBaselineMedian        = Get-Median -Values ([double[]]$wallRatios)
        perTestCandidateOverBaselineMedian = Get-Median -Values ([double[]]$perTestRatios)
        perTestRatiosByRound               = @($perTestRatios)
        matchedTests                       = @($breakdown.matchedTests)
        candidateOnlyTests                 = @($breakdown.candidateOnlyTests)
        baselineOnlyTests                  = @($breakdown.baselineOnlyTests)
        matchedCount                       = $breakdown.matchedCount
        candidateOnlyCount                 = $breakdown.candidateOnlyCount
        baselineOnlyCount                  = $breakdown.baselineOnlyCount
        candidateOnlySum                   = $breakdown.candidateOnlySum
        baselineOnlySum                    = $breakdown.baselineOnlySum
        note                               = 'Ratios are candidate / baseline; below 1 means candidate is faster. Only successful pairs are included. The perTest median uses same-name tests with at least one timing of 0.2s or longer to indicate machine drift. matchedTests requires positive cross-round medians on both sides and at least one of 0.2s or longer, so its sample can differ from perTest. The one-sided lists and sums cover tests present on only one side with a median of at least 0.2s, which helps identify splits, renames, and additions. Layers without per-test timings (race-subpkg) have empty lists and null sums.'
    }
}

function Get-TestNamePreview {
    param([object[]]$Names, [int]$Limit = 8)

    if ($null -eq $Names -or $Names.Count -eq 0) { return 'none' }
    $preview = @($Names | Select-Object -First $Limit) -join ', '
    if ($Names.Count -gt $Limit) { $preview = $preview + " ($($Names.Count) total)" }
    return $preview
}

# 读 testall 写下的耗时表：{ "TestName": 0.35, ... }
# 返回 { sum, count, top, values, file, lastWrite }；文件不存在、读不出来或解析不了时返回 $null。
function Get-TestTimes {
    param([string]$Path)

    # 不先 Test-Path：直接读，缺文件由异常分支静默返回 $null（每轮少一次 stat）。
    $raw = ''
    try {
        $raw = [IO.File]::ReadAllText($Path, (New-Object System.Text.UTF8Encoding($false)))
    } catch [System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException] {
        return $null
    } catch {
        Write-Warning "Could not read timing file $Path. $($_.Exception.Message)"
        return $null
    }
    if ([string]::IsNullOrWhiteSpace($raw)) { return $null }

    $parsed = $null
    try {
        $parsed = ConvertFrom-Json -InputObject $raw
    } catch {
        Write-Warning "Skipping invalid timing JSON in $Path. $($_.Exception.Message)"
        return $null
    }
    if ($null -eq $parsed) { return $null }

    # name→seconds 只存一份（$values）；count / top 都从它派生。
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
    }
    if ($values.Count -eq 0) { return $null }

    # 同耗时按名字做次序数兜底，top 在内容相同时也不随哈希表枚举顺序漂移。
    $top = @($values.GetEnumerator() |
        Sort-Object -Property `
            @{ Expression = { [double]$_.Value }; Descending = $true }, `
            @{ Expression = { [string]$_.Key }; Descending = $false } |
        Select-Object -First 40 |
        ForEach-Object { [ordered]@{ name = [string]$_.Key; seconds = [double]$_.Value } })

    $lastWrite = ''
    try {
        $lastWrite = (Get-Item -LiteralPath $Path).LastWriteTime.ToString('o')
    } catch {
        $lastWrite = ''
    }

    return [ordered]@{
        sum       = [Math]::Round($sum, 3)
        count     = [int]$values.Count
        top       = $top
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

# timesRuns 的一行：身份字段（root/layer/shard/run）+ Get-SerializableTimes 的同一套投影。
function New-TimesRunEntry {
    param($Snapshot, [string]$Root, [string]$Layer, $Shard, [int]$Run)

    $entry = [ordered]@{
        root  = $Root
        layer = $Layer
        shard = $Shard
        run   = $Run
    }
    $serial = Get-SerializableTimes -Snapshot $Snapshot
    foreach ($key in $serial.Keys) { $entry[$key] = $serial[$key] }
    return $entry
}

function Get-LayerCommand {
    param([string]$Layer, $Shard, [string]$GoExe, [string]$RootPath)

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
            # 应用包的界面测试不在这一层（竞态下由 testall 分片跑）
            $packages = @(& $GoExe -C $RootPath list ./internal/... | Where-Object { $_ -notlike '*/internal/app' })
            return @{ Args = @('test', '-race', '-count=1', '-short') + $packages }
        }
    }
}

function Show-OutputTail {
    param([object[]]$Tail)

    if ($null -eq $Tail -or $Tail.Count -eq 0) {
        Write-Host '    (no output)'
        return
    }
    foreach ($line in $Tail) {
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
        throw "go.mod was not found at the repository root: $full"
    }
    return $full
}

# 一棵树的 git 现场：commit / branch / dirty 文件数 / 已跟踪改动内容的 SHA256 /
# 未跟踪文件（路径 + 内容）的 SHA256 / 三者的合并指纹。
# diff 必须相对 HEAD（git diff HEAD），这样已暂存与未暂存的改动都会进入指纹；
# 只跑 git diff 会漏掉已 git add 的候选改动，让两棵不同的树指纹相同。
# 未跟踪且未忽略的文件也要进指纹，否则只在候选树新加的文件看不出来；
# 机器目录（.zcode/、temp/）不算被测代码，排除。
# dirty 仍是 git status --porcelain 的行数（会含机器目录、未跟踪目录只算一行），
# 与 untracked 的逐文件口径不同，只作现场参考。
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

    $untracked = @()
    $untrackedSha256 = ''
    $untrackedResult = Get-UntrackedFiles -RootPath $RootPath -GitExe $GitExe
    if ($null -ne $untrackedResult) {
        $untracked = @($untrackedResult.entries)
        $untrackedSha256 = $untrackedResult.sha256
    }

    # 合并指纹：commit 或任何一类改动变化都会变；顶层 git 与 roots[0].git 都带它。
    $fingerprint = ''
    if ($diffSha256 -or $untrackedSha256) {
        $fingerprint = Get-Sha256Text ("commit`n$commit`ndiff`n$diffSha256`nuntracked`n$untrackedSha256")
    }

    return [ordered]@{
        commit          = $commit
        branch          = $branch
        dirty           = [int]$dirty
        diffSha256      = $diffSha256
        untracked       = @($untracked)
        untrackedCount  = [int]$untracked.Count
        untrackedSha256 = $untrackedSha256
        fingerprint     = $fingerprint
    }
}

# ---- 自测（-SelfTest） ----
# 只断言统计与指纹逻辑，不跑 go、不写 JSON；正常量测仍然要求 -Label / -Out。
function Test-AssertTrue {
    param([bool]$Condition, [string]$Name)

    if ($Condition) {
        $script:SelfTestPassed++
    } else {
        $script:SelfTestFailed++
        Write-Host "FAIL  $Name"
    }
}

function Test-AssertEqual {
    param($Actual, $Expected, [string]$Name)

    $ok = $false
    if ($null -eq $Expected) {
        $ok = ($null -eq $Actual)
    } elseif ($null -eq $Actual) {
        $ok = $false
    } elseif (($Actual -is [double]) -or ($Expected -is [double])) {
        $ok = ([double]$Actual -eq [double]$Expected)
    } elseif (($Actual -is [int]) -or ($Expected -is [int])) {
        $ok = ([long]$Actual -eq [long]$Expected)
    } else {
        $ok = ([string]$Actual -ceq [string]$Expected)
    }

    if ($ok) {
        $script:SelfTestPassed++
    } else {
        $script:SelfTestFailed++
        Write-Host ("FAIL  {0}: expected [{1}], got [{2}]" -f $Name, $Expected, $Actual)
    }
}

function New-SelfTestRun {
    param([int]$Run, [double]$Seconds, [string]$Status = 'ok', [int]$ExitCode = 0)

    return [pscustomobject]@{ run = $Run; seconds = $Seconds; status = $Status; exitCode = $ExitCode }
}

if ($SelfTest) {
    $script:SelfTestPassed = 0
    $script:SelfTestFailed = 0
    $utf8 = New-Object System.Text.UTF8Encoding($false)

    # -- testall summary used by full/quick A/B runs --
    $pkg = 'github.com/MERURUXD/sukimi-desktop/internal/app'
    $summaries = @(
        @{ Label = 'legacy'; Status = 'ok'; Tail = '32 个测试分 4 个进程，最慢一份 1.5s，总计 2.75s' }
        @{ Label = 'legacy skipped + filter'; Status = 'ok'; Tail = '32 个测试分 4 个进程（跳过 2 个）；-run 只作用于应用包，其余包未跑，最慢一份 1.5s，总计 2.75s' }
        @{ Label = 'English'; Status = 'ok'; Tail = '32 tests across 4 workers; slowest worker 1.5s; total 2.75s' }
        @{ Label = 'English failure + notes'; Status = 'FAIL'; Tail = '32 tests across 4 workers (2 skipped); -run skipped tests outside the app package; slowest worker 1.5s; total 2.75s' }
    )
    foreach ($summary in $summaries) {
        $match = [regex]::Match(("preceding output`r`n{0}`t{1}`t{2}`r`n" -f $summary.Status, $pkg, $summary.Tail), $SummaryPattern)
        $fields = @($match.Groups | Select-Object -Skip 1 | ForEach-Object { $_.Value }) -join '|'
        $expected = "$($summary.Status)|$pkg|32|4|1.5|2.75"
        Test-AssertEqual $fields $expected ("testall summary: {0}" -f $summary.Label)
    }

    # -- Get-Median --
    Test-AssertEqual (Get-Median -Values $null) $null 'Get-Median: null input returns null'
    Test-AssertEqual (Get-Median -Values @()) $null 'Get-Median: empty input returns null'
    Test-AssertEqual (Get-Median -Values ([double[]]@(3, 1, 2))) 2 'Get-Median: odd count uses the middle value'
    Test-AssertEqual (Get-Median -Values ([double[]]@(4, 1, 3, 2))) 2.5 'Get-Median: even count averages the central pair'
    Test-AssertEqual (Get-Median -Values ([double[]]@(1.2345, 2.3456))) 1.79 'Get-Median: rounds to three decimals'
    Test-AssertEqual (Get-Median -Values ([double[]]@(1.1111, 2.2222, 3.3333))) 2.222 'Get-Median: rounds a single item as well'

    # -- Get-PerTestRatioMedian --
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline $null -Candidate @{ a = 1.0 }) $null 'perTest: baseline is null'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ a = 1.0 } -Candidate $null) $null 'perTest: candidate is null'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{} -Candidate @{}) $null 'perTest: both inputs empty'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ a = 1.0 } -Candidate @{ b = 1.0 }) $null 'perTest: no test names in common'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ a = 0.19 } -Candidate @{ a = 0.19 }) $null 'perTest: both timings are below 0.2s'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ a = 0.0 } -Candidate @{ a = 1.0 }) $null 'perTest: skip a zero baseline'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ a = 1.0 } -Candidate @{ a = 1.5 }) 1.5 'perTest: one matching test'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ a = 1.0; b = 2.0 } -Candidate @{ a = 1.5; b = 1.0 }) 1.0 'perTest: median across matched tests'

    # -- 归因计数 --
    $baselineRounds = @(
        @{ A = 1.0; B = 0.5; C = 0.3; D = 0.15; E = 0.0; F = 1.2; I = 0.0 },
        @{ A = 1.0; B = 0.5; C = 0.3; D = 0.15; E = 0.0; F = 1.2; I = 0.0 }
    )
    $candidateRounds = @(
        @{ A = 1.2; B = 0.6; C = 0.4; D = 0.15; E = 0.0; G = 0.5; H = 0.1; I = 0.25 },
        @{ A = 1.2; B = 0.6; C = 0.4; D = 0.15; E = 0.0; G = 0.5; H = 0.1; I = 0.25 }
    )
    $breakdown = Get-PerTestBreakdown -BaselineRounds $baselineRounds -CandidateRounds $candidateRounds
    Test-AssertEqual (($breakdown.matchedTests -join ',')) 'A,B,C' 'attribution: matched names in ordinal order'
    Test-AssertEqual $breakdown.matchedCount 3 'attribution: matched count'
    Test-AssertEqual (($breakdown.candidateOnlyTests -join ',')) 'G' 'attribution: candidateOnly excludes sub-0.2s and any baseline matches'
    Test-AssertEqual $breakdown.candidateOnlyCount 1 'attribution: candidateOnly count'
    Test-AssertEqual $breakdown.candidateOnlySum 0.5 'attribution: candidateOnly total'
    Test-AssertEqual (($breakdown.baselineOnlyTests -join ',')) 'F' 'attribution: baselineOnly'
    Test-AssertEqual $breakdown.baselineOnlyCount 1 'attribution: baselineOnly count'
    Test-AssertEqual $breakdown.baselineOnlySum 1.2 'attribution: baselineOnly total'

    $emptyBreakdown = Get-PerTestBreakdown -BaselineRounds @() -CandidateRounds @()
    Test-AssertEqual $emptyBreakdown.matchedCount 0 'attribution: count is zero without data'
    Test-AssertEqual $emptyBreakdown.candidateOnlySum $null 'attribution: sum is null without data'

    # -- 归因门槛与 perTest 同向：较大者过 0.2s，不因 candidate 侧变小就丢样本 --
    # 2.0s 降到 0.19s 是典型的性能优化，必须仍然算同名（旧实现只按 candidate < 0.2 跳过，会把它弄丢）。
    $fastBreakdown = Get-PerTestBreakdown -BaselineRounds @(@{ X = 2.0; Y = 1.0 }) -CandidateRounds @(@{ X = 0.19; Y = 1.0 })
    Test-AssertEqual (($fastBreakdown.matchedTests -join ',')) 'X,Y' 'attribution: 2.0s baseline and 0.19s candidate still match'
    Test-AssertEqual $fastBreakdown.matchedCount 2 'attribution: substantially faster tests are not marked missing'
    Test-AssertEqual $fastBreakdown.candidateOnlyCount 0 'attribution: matched tests are excluded from candidateOnly'
    Test-AssertEqual $fastBreakdown.baselineOnlyCount 0 'attribution: matched tests are excluded from baselineOnly'
    Test-AssertEqual (Get-PerTestRatioMedian -Baseline @{ X = 2.0; Y = 1.0 } -Candidate @{ X = 0.19; Y = 1.0 }) 0.548 'attribution: perTest includes the 2.0s to 0.19s match'

    # 0.2s 精确边界：两边都是 0.2 进 matched；只在 candidate 的 0.2 进 candidateOnly。
    $edgeBreakdown = Get-PerTestBreakdown -BaselineRounds @(@{ B = 0.2 }) -CandidateRounds @(@{ B = 0.2; C = 0.2 })
    Test-AssertEqual (($edgeBreakdown.matchedTests -join ',')) 'B' 'attribution: exact 0.2s boundary counts as matched'
    Test-AssertEqual (($edgeBreakdown.candidateOnlyTests -join ',')) 'C' 'attribution: exact 0.2s boundary counts as candidateOnly'

    # 同一组数据走 A/B 层：perTest 与 matchedCount 都含 X，console 的「同名 N 个」不再少报。
    $fastAb = Get-AbLayerResult -CandidateRuns @((New-SelfTestRun -Run 1 -Seconds 10.0), (New-SelfTestRun -Run 2 -Seconds 10.0)) `
        -BaselineRuns @((New-SelfTestRun -Run 1 -Seconds 10.0), (New-SelfTestRun -Run 2 -Seconds 10.0)) `
        -TimesByRun @{
            'candidate|quick|1' = @{ X = 0.19; Y = 1.0 }
            'candidate|quick|2' = @{ X = 0.19; Y = 1.0 }
            'baseline|quick|1'  = @{ X = 2.0; Y = 1.0 }
            'baseline|quick|2'  = @{ X = 2.0; Y = 1.0 }
        } -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'quick' -Rounds 2
    Test-AssertEqual $fastAb.perTestCandidateOverBaselineMedian 0.548 'A/B: perTest includes matching tests with large speedups'
    Test-AssertEqual $fastAb.matchedCount 2 'A/B: matched count and perTest samples agree'

    # 两边同名但都低于 0.2s：两边都不算（与 perTest 跳过一致），不是「消失」也不是「新加」。
    $smallBreakdown = Get-PerTestBreakdown -BaselineRounds @(@{ S = 0.19 }) -CandidateRounds @(@{ S = 0.19 })
    Test-AssertEqual ($smallBreakdown.matchedCount + $smallBreakdown.candidateOnlyCount + $smallBreakdown.baselineOnlyCount) 0 'attribution: a matched test below the threshold on both sides is excluded'

    # -- A/B 成功配对过滤与 withheld --
    $baseRuns = @(1..3 | ForEach-Object { New-SelfTestRun -Run $_ -Seconds 12.0 })
    $candRuns = @(1..3 | ForEach-Object { New-SelfTestRun -Run $_ -Seconds 10.0 })
    $ab = Get-AbLayerResult -CandidateRuns $candRuns -BaselineRuns $baseRuns -TimesByRun @{} `
        -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'quick' -Rounds 3
    Test-AssertEqual $ab.withheld $false 'A/B: three successful pairs do not withhold results'
    Test-AssertEqual $ab.validPairs 3 'A/B: all three successful pairs included'
    Test-AssertEqual $ab.candidateMedianSeconds 10.0 'A/B: candidate median'
    Test-AssertEqual $ab.baselineMedianSeconds 12.0 'A/B: baseline median'
    Test-AssertEqual $ab.candidateOverBaselineMedian 0.833 'A/B: median paired wall-clock ratio'

    $ab = Get-AbLayerResult -CandidateRuns @($candRuns[0], (New-SelfTestRun -Run 2 -Seconds 10.0 -Status 'FAIL' -ExitCode 1), $candRuns[2]) `
        -BaselineRuns $baseRuns -TimesByRun @{} -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'quick' -Rounds 3
    Test-AssertEqual $ab.withheld $false 'A/B: two successful pairs remain after one failure'
    Test-AssertEqual $ab.validPairs 2 'A/B: runs with FAIL status are excluded'

    $ab = Get-AbLayerResult -CandidateRuns @($candRuns[0], (New-SelfTestRun -Run 2 -Seconds 10.0 -Status 'ok' -ExitCode 1), $candRuns[2]) `
        -BaselineRuns $baseRuns -TimesByRun @{} -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'quick' -Rounds 3
    Test-AssertEqual $ab.validPairs 2 'A/B: good status with nonzero exit code is still excluded'

    $ab = Get-AbLayerResult -CandidateRuns @($candRuns[0], (New-SelfTestRun -Run 2 -Seconds 10.0 -Status 'FAIL' -ExitCode 1), (New-SelfTestRun -Run 3 -Seconds 10.0 -Status 'FAIL' -ExitCode 1)) `
        -BaselineRuns $baseRuns -TimesByRun @{} -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'quick' -Rounds 3
    Test-AssertEqual $ab.withheld $true 'A/B: results withheld with fewer than two successful pairs'
    Test-AssertEqual $ab.validPairs 1 'A/B: successful pair count recorded when results are withheld'
    Test-AssertEqual $ab.candidateMedianSeconds $null 'A/B: median is null when results are withheld'
    Test-AssertTrue ($ab.reason -like '*fewer than 2 successful pairs*') 'A/B: readable reason for withholding results'

    $ab = Get-AbLayerResult -CandidateRuns @($candRuns[0], (New-SelfTestRun -Run 2 -Seconds 10.0 -Status 'FAIL' -ExitCode 1), $candRuns[2]) `
        -BaselineRuns $baseRuns -TimesByRun @{
            'candidate|quick|1' = @{ t = 1.0 }
            # 失败轮独有的名字：若归因没过滤失败轮，它会以 5.0s 进 candidateOnly。
            'candidate|quick|2' = @{ t = 100.0; OnlyFailed = 5.0 }
            'candidate|quick|3' = @{ t = 3.0 }
            'baseline|quick|1'  = @{ t = 1.0 }
            'baseline|quick|2'  = @{ t = 1.0; OnlyFailedBase = 7.0 }
            'baseline|quick|3'  = @{ t = 1.0 }
        } -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'quick' -Rounds 3
    Test-AssertEqual (@($ab.perTestRatiosByRound).Count) 2 'A/B: per-test ratios use only successful pairs'
    Test-AssertEqual $ab.perTestCandidateOverBaselineMedian 2.0 'A/B: failed runs with a 100x ratio do not affect the median'
    Test-AssertEqual $ab.matchedCount 1 'A/B: attribution uses only successful pairs'
    Test-AssertEqual (@($ab.candidateOnlyTests).Count) 0 'A/B: tests unique to failed runs excluded from candidateOnly'
    Test-AssertEqual $ab.candidateOnlySum 0 'A/B: tests unique to failed runs excluded from candidateOnlySum'
    Test-AssertEqual (@($ab.baselineOnlyTests).Count) 0 'A/B: baseline tests unique to failed runs excluded from baselineOnly'
    Test-AssertEqual $ab.baselineOnlySum 0 'A/B: baseline tests unique to failed runs excluded from baselineOnlySum'

    $ab = Get-AbLayerResult -CandidateRuns $candRuns -BaselineRuns $baseRuns -TimesByRun @{} `
        -CandidateName 'candidate' -BaselineName 'baseline' -Layer 'race-subpkg' -Rounds 3
    Test-AssertEqual $ab.withheld $false 'A/B: wall-clock results are available without timing tables'
    Test-AssertEqual $ab.perTestCandidateOverBaselineMedian $null 'A/B: perTest is null without a timing table'
    Test-AssertEqual $ab.candidateOnlySum $null 'A/B: attribution sum is null without a timing table'

    # -- 未跟踪指纹 --
    Test-AssertTrue (Test-MachinePath -Path '.zcode') 'fingerprint: .zcode is machine-local'
    Test-AssertTrue (Test-MachinePath -Path '.zcode/agents/x') 'fingerprint: .zcode/ children are machine-local'
    Test-AssertTrue (Test-MachinePath -Path 'temp/out.json') 'fingerprint: temp/ is machine-local'
    Test-AssertTrue (-not (Test-MachinePath -Path 'a/.zcode')) 'fingerprint: nested .zcode is not a root machine-local directory'
    Test-AssertTrue (-not (Test-MachinePath -Path '.zcodex')) 'fingerprint: similar prefixes are not machine-local'

    $tempRoot = Join-Path ([IO.Path]::GetTempPath()) ("sukimi-measure-selftest-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tempRoot -Force | Out-Null
    try {
        $gitExe = Get-Executable 'git'
        $init = Invoke-Native -FilePath $gitExe -Arguments @('-C', $tempRoot, 'init', '-q')
        Test-AssertEqual $init.ExitCode 0 'fingerprint: initialize a temporary Git repository'
        if ($init.ExitCode -eq 0) {
            New-Item -ItemType Directory -Path (Join-Path $tempRoot 'sub') -Force | Out-Null
            New-Item -ItemType Directory -Path (Join-Path $tempRoot '.zcode') -Force | Out-Null
            New-Item -ItemType Directory -Path (Join-Path $tempRoot 'temp') -Force | Out-Null
            [IO.File]::WriteAllText((Join-Path $tempRoot 'b.txt'), 'bravo', $utf8)
            [IO.File]::WriteAllText((Join-Path $tempRoot 'a.txt'), 'alpha', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $tempRoot 'sub') 'c.txt'), 'charlie', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $tempRoot '.zcode') 'machine.txt'), 'x', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $tempRoot 'temp') 'output.json'), 'y', $utf8)

            $first = Get-UntrackedFiles -RootPath $tempRoot -GitExe $gitExe
            Test-AssertTrue ($null -ne $first) 'fingerprint: untracked files can be listed'
            if ($null -ne $first) {
                Test-AssertEqual ((@($first.entries | ForEach-Object { $_.path }) -join ',')) 'a.txt,b.txt,sub/c.txt' 'fingerprint: ordinal sorting excludes machine-local directories'
                $firstSha = [string]$first.sha256
                Test-AssertTrue ($firstSha.Length -eq 64) 'fingerprint: SHA-256 has 64 digits'
                $second = Get-UntrackedFiles -RootPath $tempRoot -GitExe $gitExe
                Test-AssertEqual ([string]$second.sha256) $firstSha 'fingerprint: unchanged content has a stable fingerprint'
                [IO.File]::WriteAllText((Join-Path $tempRoot 'a.txt'), 'alpha2', $utf8)
                $third = Get-UntrackedFiles -RootPath $tempRoot -GitExe $gitExe
                Test-AssertTrue ([string]$third.sha256 -ne $firstSha) 'fingerprint: changed file contents change the fingerprint'
                [IO.File]::WriteAllText((Join-Path (Join-Path $tempRoot '.zcode') 'machine.txt'), 'changed', $utf8)
                $fourth = Get-UntrackedFiles -RootPath $tempRoot -GitExe $gitExe
                Test-AssertEqual ([string]$fourth.sha256) ([string]$third.sha256) 'fingerprint: machine-local changes do not affect the fingerprint'
            }
        }

        # -- Get-GitInfo：commit + diff HEAD + untracked 的合成指纹 --
        # 单独一个临时仓库：先提交一次干净树，再依次制造暂存/未暂存/未跟踪/新 commit，
        # 断言每一类改动都会改变 fingerprint、暂存与未暂存不改 commit；
        # .zcode/ 与 temp/ 的改动在 Get-GitInfo 层也不影响 fingerprint。
        $gitRoot = Join-Path $tempRoot 'gitinfo-repo'
        New-Item -ItemType Directory -Path $gitRoot -Force | Out-Null
        $gitInit = Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'init', '-q')
        Test-AssertEqual $gitInit.ExitCode 0 'Get-GitInfo: initialize a temporary Git repository'
        if ($gitInit.ExitCode -eq 0) {
            # 不让本机全局 git 配置（换行、签名、钩子、身份）决定自测结果。
            foreach ($config in @(
                    @('user.name', 'selftest'),
                    @('user.email', 'selftest@example.invalid'),
                    @('core.autocrlf', 'false'),
                    @('commit.gpgsign', 'false'),
                    @('core.hooksPath', (Join-Path $gitRoot '.git\hooks')))) {
                [void](Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'config', '--local', $config[0], $config[1]))
            }
            New-Item -ItemType Directory -Path (Join-Path $gitRoot 'sub') -Force | Out-Null
            New-Item -ItemType Directory -Path (Join-Path $gitRoot '.zcode') -Force | Out-Null
            New-Item -ItemType Directory -Path (Join-Path $gitRoot 'temp') -Force | Out-Null
            [IO.File]::WriteAllText((Join-Path $gitRoot 'a.txt'), 'alpha', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $gitRoot 'sub') 'c.txt'), 'charlie', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $gitRoot '.zcode') 'state.txt'), 'machine', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $gitRoot 'temp') 'out.json'), '{}', $utf8)
            [void](Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'add', 'a.txt', 'sub/c.txt'))
            $firstCommit = Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'commit', '-q', '-m', 'first')
            Test-AssertEqual $firstCommit.ExitCode 0 'Get-GitInfo: initial commit created'

            $clean = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertTrue ($clean.commit.Length -ge 40) 'Get-GitInfo: record the commit'
            Test-AssertTrue (-not [string]::IsNullOrWhiteSpace($clean.branch)) 'Get-GitInfo: record the branch'
            Test-AssertEqual (([string]$clean.diffSha256).Length) 64 'Get-GitInfo: clean tree still has a 64-digit diff hash'
            Test-AssertEqual $clean.untrackedCount 0 'Get-GitInfo: clean tree has no untracked files after machine-local exclusions'
            Test-AssertEqual (([string]$clean.fingerprint).Length) 64 'Get-GitInfo: combined fingerprint has 64 digits'

            # 只暂存不留在工作区：普通 git diff 为空，diff HEAD 必须能看到。
            [IO.File]::WriteAllText((Join-Path $gitRoot 'a.txt'), 'alpha-staged', $utf8)
            [void](Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'add', 'a.txt'))
            $plainDiff = Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'diff')
            Test-AssertEqual (([string]$plainDiff.StdOut).Trim()) '' 'Get-GitInfo: git diff without HEAD skips staged-only changes'
            $staged = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertEqual ([string]$staged.commit) ([string]$clean.commit) 'Get-GitInfo: staged changes do not change the commit'
            Test-AssertTrue ([string]$staged.diffSha256 -ne [string]$clean.diffSha256) 'Get-GitInfo: staged changes appear in the diff'
            Test-AssertTrue ([string]$staged.fingerprint -ne [string]$clean.fingerprint) 'Get-GitInfo: staged changes alter the fingerprint'

            # 回到干净树，只改工作区、不暂存。
            [void](Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'checkout', '-q', 'HEAD', '--', 'a.txt'))
            [IO.File]::WriteAllText((Join-Path $gitRoot 'a.txt'), 'alpha-unstaged', $utf8)
            $unstaged = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertEqual ([string]$unstaged.commit) ([string]$clean.commit) 'Get-GitInfo: unstaged changes do not change the commit'
            Test-AssertTrue ([string]$unstaged.diffSha256 -ne [string]$staged.diffSha256) 'Get-GitInfo: unstaged changes appear in the diff'
            Test-AssertTrue ([string]$unstaged.fingerprint -ne [string]$staged.fingerprint) 'Get-GitInfo: unstaged changes alter the fingerprint'

            # 新增未跟踪文件：diff 不变，untracked 与 fingerprint 必须变。
            [IO.File]::WriteAllText((Join-Path $gitRoot 'new.txt'), 'delta', $utf8)
            $withUntracked = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertEqual $withUntracked.untrackedCount 1 'Get-GitInfo: newly untracked file is included'
            Test-AssertEqual ((@($withUntracked.untracked | ForEach-Object { $_.path }) -join ',')) 'new.txt' 'Get-GitInfo: untracked listing includes the path'
            Test-AssertTrue ([string]$withUntracked.fingerprint -ne [string]$unstaged.fingerprint) 'Get-GitInfo: newly untracked file alters the fingerprint'

            # 修改已有未跟踪文件的内容：路径与数量不变，内容哈希与 fingerprint 必须变。
            # 没有这条，把内容哈希退化成路径/数量仍会通过自测。
            [IO.File]::WriteAllText((Join-Path $gitRoot 'new.txt'), 'delta-changed', $utf8)
            $untrackedEdited = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertEqual $untrackedEdited.untrackedCount 1 'Get-GitInfo: editing an untracked file does not change the count'
            Test-AssertEqual ((@($untrackedEdited.untracked | ForEach-Object { $_.path }) -join ',')) 'new.txt' 'Get-GitInfo: editing an untracked file does not change its path'
            Test-AssertTrue ([string]$untrackedEdited.untrackedSha256 -ne [string]$withUntracked.untrackedSha256) 'Get-GitInfo: editing an untracked file changes untrackedSha256'
            Test-AssertTrue ([string]$untrackedEdited.fingerprint -ne [string]$withUntracked.fingerprint) 'Get-GitInfo: editing an untracked file changes the fingerprint'

            # 提交后变回干净树：commit 与 fingerprint 都必须变。
            [void](Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'add', 'a.txt', 'new.txt'))
            $secondCommit = Invoke-Native -FilePath $gitExe -Arguments @('-C', $gitRoot, 'commit', '-q', '-m', 'second')
            Test-AssertEqual $secondCommit.ExitCode 0 'Get-GitInfo: create a second commit in the temporary repository'
            $committed = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertTrue ([string]$committed.commit -ne [string]$clean.commit) 'Get-GitInfo: a new commit changes the commit ID'
            Test-AssertEqual $committed.untrackedCount 0 'Get-GitInfo: untracked list is empty after committing'
            Test-AssertTrue ([string]$committed.fingerprint -ne [string]$withUntracked.fingerprint) 'Get-GitInfo: a new commit changes the fingerprint'
            Test-AssertTrue ([string]$committed.fingerprint -ne [string]$clean.fingerprint) 'Get-GitInfo: clean trees at different commits have distinct fingerprints'

            # 机器目录只在工作区里改：untracked 已排除，diff 与 fingerprint 都不能变。
            [IO.File]::WriteAllText((Join-Path (Join-Path $gitRoot '.zcode') 'state.txt'), 'machine-changed', $utf8)
            [IO.File]::WriteAllText((Join-Path (Join-Path $gitRoot 'temp') 'out.json'), '{"changed":true}', $utf8)
            $machine = Get-GitInfo -RootPath $gitRoot -GitExe $gitExe
            Test-AssertEqual ([string]$machine.untrackedSha256) ([string]$committed.untrackedSha256) 'Get-GitInfo: machine-local changes do not affect untracked files'
            Test-AssertEqual ([string]$machine.diffSha256) ([string]$committed.diffSha256) 'Get-GitInfo: machine-local changes do not affect the diff'
            Test-AssertEqual ([string]$machine.fingerprint) ([string]$committed.fingerprint) 'Get-GitInfo: machine-local changes do not affect the fingerprint'
            Test-AssertEqual $machine.untrackedCount 0 'Get-GitInfo: machine-local directories excluded from the untracked list'
        }

        # -- 耗时表快照：只解析一次，count / top 从 values 派生 --
        $timesFile = Join-Path $tempRoot 'times.json'
        [IO.File]::WriteAllText($timesFile, '{"b":1.5,"a":0.5,"c":2.5}', $utf8)
        $snapshot = Get-TestTimes -Path $timesFile
        Test-AssertTrue ($null -ne $snapshot) 'timing table: parse successfully'
        if ($null -ne $snapshot) {
            Test-AssertEqual $snapshot.count 3 'timing table: count'
            Test-AssertEqual $snapshot.sum 4.5 'timing table: sum'
            Test-AssertEqual ((@($snapshot.top | ForEach-Object { $_.name }) -join ',')) 'c,b,a' 'timing table: top results in descending duration order'
            Test-AssertEqual $snapshot.values.Count 3 'timing table: values count matches the count field'
        }
        [IO.File]::WriteAllText($timesFile, '{"b":1.0,"a":1.0,"c":2.0}', $utf8)
        $tieSnapshot = Get-TestTimes -Path $timesFile
        Test-AssertEqual ((@($tieSnapshot.top | ForEach-Object { $_.name }) -join ',')) 'c,a,b' 'timing table: equal durations sorted by ordinal name'
        Test-AssertEqual (Get-TestTimes -Path (Join-Path $tempRoot 'missing-times.json')) $null 'timing table: missing file returns null'
    } finally {
        Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue
    }

    $serial = Get-SerializableTimes -Snapshot ([ordered]@{ sum = 1.0; count = 2; top = @(); values = @{ a = 1.0 }; file = 'f'; lastWrite = 'l' })
    Test-AssertEqual ((@($serial.Keys) -join ',')) 'sum,count,top,file,lastWrite' 'serialization: projected fields match top-level times'
    Test-AssertTrue (-not ($serial.Keys -contains 'values')) 'serialization: values are omitted'
    $entry = New-TimesRunEntry -Snapshot ([ordered]@{ sum = 1.0; count = 2; top = @(); values = @{ a = 1.0 }; file = 'f'; lastWrite = 'l' }) -Root 'r' -Layer 'quick' -Shard $null -Run 1
    Test-AssertEqual ((@($entry.Keys) -join ',')) 'root,layer,shard,run,sum,count,top,file,lastWrite' 'timesRuns: identity fields and projected timings'
    Test-AssertTrue (-not ($entry.Keys -contains 'values')) 'timesRuns: values are omitted'

    Test-AssertEqual ((@(Get-OutputTail -Text "a`n`nb`nc" -Lines 2) -join ',')) 'b,c' 'output tail: find the last nonempty line'

    Write-Host ''
    if ($script:SelfTestFailed -gt 0) {
        Write-Host ("Self-test failed: {0} passed, {1} failed" -f $script:SelfTestPassed, $script:SelfTestFailed)
        exit 1
    }
    Write-Host ("Self-test passed: {0} checks" -f $script:SelfTestPassed)
    exit 0
}

# ---- 参数校验 ----
if ([string]::IsNullOrWhiteSpace($Label)) {
    throw '-Label is required. Use a name such as baseline or candidate, or run -SelfTest.'
}
if ([string]::IsNullOrWhiteSpace($Out)) {
    throw '-Out is required. Provide a JSON output path, or run -SelfTest.'
}

$LayerList = @()
foreach ($piece in ($Layers -split ',')) {
    $name = $piece.Trim()
    if (-not $name) { continue }
    if ($name -notin $KnownLayers) {
        throw "Unknown layer '$name'. Available layers: $($KnownLayers -join ', ')"
    }
    if ($LayerList -notcontains $name) { $LayerList += $name }
}
if ($LayerList.Count -eq 0) {
    throw "-Layers must include at least one of: $($KnownLayers -join ', ')"
}

$ShardList = @()
if (-not [string]::IsNullOrWhiteSpace($QuickShards)) {
    foreach ($piece in ($QuickShards -split ',')) {
        $text = $piece.Trim()
        if (-not $text) { continue }
        $shard = 0
        if (-not [int]::TryParse($text, [ref]$shard) -or $shard -lt 1) {
            throw "-QuickShards requires positive integer counts; got '$text'."
        }
        if ($ShardList -notcontains $shard) { $ShardList += $shard }
    }
    if (($ShardList.Count -gt 0) -and ($LayerList -notcontains 'quick')) {
        throw '-QuickShards requires quick in -Layers.'
    }
}

$AbMode = -not [string]::IsNullOrWhiteSpace($AbRoot)
if ($AbMode) {
    if ($Runs -lt 3) {
        throw '-AbRoot requires at least 3 interleaved rounds. Set -Runs to 3 or more.'
    }
    if ($ShardList.Count -gt 0) {
        throw '-QuickShards cannot be combined with -AbRoot because it only runs against the candidate.'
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
        throw "-AbName and -RootName must differ; both are '$AbName'."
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
            throw "-PinTimes needs the $layer timing file, but the user cache directory is unavailable."
        }
        $path = $TimesFiles[$layer]
        if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
            throw "-PinTimes needs the $layer timing file at $path. Run the $layer layer once to create it."
        }
        $raw = [IO.File]::ReadAllText($path, (New-Object System.Text.UTF8Encoding($false)))
        $snapshot = Get-TestTimes -Path $path
        if ($null -eq $snapshot) {
            throw "-PinTimes could not read the $layer timing file: $path"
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
    Write-Host ("root     {0}  {1}  {2} @ {3} (dirty {4}, diff {5}, untracked {6} {7}, fingerprint {8})" -f `
        $rootInfo.name, $rootInfo.path, $git.branch, $git.commit, $git.dirty, `
        (Get-ShortHash -Hash $git.diffSha256), $git.untrackedCount, `
        (Get-ShortHash -Hash $git.untrackedSha256), (Get-ShortHash -Hash $git.fingerprint))
}
Write-Host "machine  cpu=$Cpu  $GoField"
Write-Host "start    CPU load $CpuLoadStart%, thermal zone $TemperatureStart°C"
foreach ($layer in $SeedTimes.Keys) {
    $seed = $SeedTimes[$layer]
    $seedShort = Get-ShortHash -Hash $seed.sha256
    Write-Host ("seed     {0}  {1} entries, total {2}s, sha256={3}" -f $layer, $seed.count, $seed.sum, $seedShort)
}
Write-Host "plan     $($Plan.Count) measurements"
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
    Write-Host "[$stepIndex/$($Plan.Count)] $($rootSpec.Name) $title round $runIndex"

    $command = Get-LayerCommand -Layer $layer -Shard $shard -GoExe $GoExe -RootPath $rootPath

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
    $cpuLoadAfter = Get-CpuLoad
    $temperatureAfter = Get-TemperatureC
    $failureTail = @(Get-OutputTail -Text ($result.StdOut + "`n" + $result.StdErr) -Lines 40)

    # 本轮写出的耗时表只解析一次：timesSumAfter / timesRuns / 顶层 times 共用这份快照。
    $timesPath = $null
    if ($TimesFiles.Contains($layer)) { $timesPath = $TimesFiles[$layer] }
    $timesSnapshot = $null
    if ($null -ne $timesPath) { $timesSnapshot = Get-TestTimes -Path $timesPath }
    $timesSumAfter = $null
    if ($null -ne $timesSnapshot) { $timesSumAfter = $timesSnapshot.sum }
    if ($null -ne $timesPath -and $null -eq $timesSnapshot -and -not $TimesWarned.ContainsKey($timesPath)) {
        # 正常路径不 stat；只有读不到时才确认一次存在性，保住「没有该表」的提示。
        if (-not (Test-Path -LiteralPath $timesPath -PathType Leaf)) {
            Write-Warning "Skipping missing timing file: $timesPath"
            $TimesWarned[$timesPath] = $true
        }
    }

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
            Write-Warning "No testall summary line in the output for $title."
        }
    }

    # 汇总行的「总计」和仓库口径一致；没有汇总行（race）时用 Stopwatch 墙钟
    $seconds = $result.Seconds
    if ($null -ne $summarySeconds) { $seconds = $summarySeconds }

    $shardValue = $null
    if ($null -ne $shard) { $shardValue = [int]$shard }

    # 快照留在这一轮名下；只有默认分片数的轮进顶层 times。
    if ($null -ne $timesSnapshot) {
        [void]$TimesRuns.Add((New-TimesRunEntry -Snapshot $timesSnapshot -Root $rootSpec.Name -Layer $layer -Shard $shardValue -Run $runIndex))
        if ($null -eq $shard) {
            if (-not $TimesDefault.ContainsKey($rootSpec.Name)) { $TimesDefault[$rootSpec.Name] = @{} }
            $TimesDefault[$rootSpec.Name][$layer] = $timesSnapshot
            # 逐测试映射只有 A/B 汇总会读，普通量测不必为每轮留一份。
            if ($AbMode) {
                $TimesByRun["$($rootSpec.Name)|$layer|$runIndex"] = $timesSnapshot.values
            }
        }
    }

    $timesLastWrite = $null
    if ($null -ne $timesSnapshot) { $timesLastWrite = $timesSnapshot.lastWrite }
    $timesFileForRun = $timesPath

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

    Write-Host "    $status  seconds=$seconds  wall=$($result.Seconds)  exit=$exitCode"
    Write-Host "    TIME_WAIT $timeWaitBefore -> $timeWaitAfter; timing total $timesSumBefore -> $timesSumAfter; CPU $cpuLoadBefore% -> $cpuLoadAfter%; temperature $temperatureBefore°C -> $temperatureAfter°C"
    if ($null -ne $timesSnapshot) {
        Write-Host "    Timing file $($timesSnapshot.file) ($($timesSnapshot.count) entries, $($timesSnapshot.sum)s total, written $($timesSnapshot.lastWrite))"
    }

    if ($exitCode -ne 0) {
        $Failed = $true
        Write-Host '    Output tail:'
        Show-OutputTail -Tail $failureTail
    }
}

# ---- A/B 汇总（逐层：中位数、配对墙钟比、逐测试漂移比与归因） ----
$Ab = $null
if ($AbMode) {
    $candidate = $RootSpecs[0].Name
    $baseline = $RootSpecs[1].Name
    $layerResults = [ordered]@{}
    foreach ($layer in $LayerList) {
        $candidateRuns = @($RunsOut | Where-Object { $_.root -eq $candidate -and $_.layer -eq $layer -and $null -eq $_.shard })
        $baselineRuns = @($RunsOut | Where-Object { $_.root -eq $baseline -and $_.layer -eq $layer -and $null -eq $_.shard })
        if ($candidateRuns.Count -eq 0 -or $baselineRuns.Count -eq 0) { continue }
        $layerResults[$layer] = Get-AbLayerResult -CandidateRuns $candidateRuns -BaselineRuns $baselineRuns `
            -TimesByRun $TimesByRun -CandidateName $candidate -BaselineName $baseline -Layer $layer -Rounds $Runs
    }
    $Ab = [ordered]@{
        rounds = $Runs
        order  = 'Interleaved rounds: candidate first on odd rounds, baseline first on even rounds'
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
    throw "Could not read back the written JSON report: $OutPath"
}

# ---- 人读汇总表 ----
$GccDisplay = $GccLine
if (-not $GccDisplay) { $GccDisplay = '(not found)' }

Write-Host ''
# label / script / root / machine 已在开跑前打印过，这里只补收尾独有的现场与产物。
Write-Host "created  $Created"
Write-Host "gcc      $GccDisplay"
Write-Host "json     $OutPath"
Write-Host ''
Write-Host 'Seconds is the testall summary total when From is summary; otherwise it is the stopwatch wall time.'
Write-Host 'Wall is the elapsed wall time of the entire command, in seconds.'
Write-Host ''
Write-Host ($DisplayRows | Format-Table -AutoSize | Out-String -Width 240)
foreach ($rootItem in $RootsOut) {
    if (-not $TimesDefaultOut.Contains($rootItem.name)) { continue }
    foreach ($layer in $TimesDefaultOut[$rootItem.name].Keys) {
        $snapshot = $TimesDefaultOut[$rootItem.name][$layer]
        Write-Host "times[$($rootItem.name)][$layer]  count=$($snapshot.count)  sum=$($snapshot.sum)s  $($snapshot.file)"
    }
}
Write-Host 'Timing snapshots from the shard sweep appear in timesRuns only; times is reserved for default shard counts.'

if ($null -ne $Ab) {
    Write-Host ''
    Write-Host 'A/B medians (candidate / baseline; below 1 means candidate is faster; successful pairs only)'
    foreach ($layer in $Ab.layers.Keys) {
        $row = $Ab.layers[$layer]
        if ($row.withheld) {
            Write-Host ("  {0}: results withheld ({1}; successful pairs {2}/{3})" -f `
                $layer, $row.reason, $row.validPairs, $row.totalPairs)
            continue
        }
        Write-Host ("  {0}: candidate {1}s  baseline {2}s  paired wall-time ratio {3}  per-test drift ratio {4} (successful pairs {5}/{6})" -f `
            $layer, $row.candidateMedianSeconds, $row.baselineMedianSeconds, `
            $row.candidateOverBaselineMedian, $row.perTestCandidateOverBaselineMedian, `
            $row.validPairs, $row.totalPairs)
        if ($null -eq $row.candidateOnlySum) {
            Write-Host '      No per-test timings for this layer; cannot distinguish drift from split tests.'
        } else {
            Write-Host ("      matched {0}; candidate only {1} ({2}s); baseline only {3} ({4}s)" -f `
                $row.matchedCount, $row.candidateOnlyCount, $row.candidateOnlySum, `
                $row.baselineOnlyCount, $row.baselineOnlySum)
            if ($row.candidateOnlyCount -gt 0) {
                Write-Host ("      Candidate only: {0}" -f (Get-TestNamePreview -Names $row.candidateOnlyTests))
            }
            if ($row.baselineOnlyCount -gt 0) {
                Write-Host ("      Baseline only: {0}" -f (Get-TestNamePreview -Names $row.baselineOnlyTests))
            }
        }
    }
}

Write-Host ''
if ($Failed) {
    Write-Host "Failed: at least one run exited with a nonzero code. JSON report: $OutPath"
    exit 1
}
Write-Host "Done. JSON report: $OutPath"
exit 0
