# 发布版由 MyGo 打包。额外参数原样转给 mygo build。
# mygo_nowebview 去掉 Windows 的 WebView2 依赖；以后若要嵌网页须先去掉这个标签。

$ErrorActionPreference = 'Stop'
$go = (Get-Command go -CommandType Application | Select-Object -First 1).Source
$root = Split-Path -Parent $PSScriptRoot
$savedFlags = $env:GOFLAGS
$platforms = $null
for ($i = 0; $i -lt $args.Count; $i++) {
    if ($args[$i] -ceq '--') { break }
    if ($args[$i] -cmatch '^--?platform=(.*)$') {
        $platforms = $Matches[1]
    } elseif ($args[$i] -cin @('-platform', '--platform')) {
        $i++
        $platforms = $args[$i]
    }
}
if ($null -eq $platforms) {
    $platforms = (& $go env GOHOSTOS GOHOSTARCH) -join '/'
    if ($LASTEXITCODE -ne 0) { throw 'go env failed.' }
}

$macRuntimeStage = $null
$downloadDir = $null
Push-Location $root
try {
    $env:GOFLAGS = (@($savedFlags, '-tags=mygo_nowebview') | Where-Object { $_ }) -join ' '
    if (($platforms -split ',') -cmatch '^\s*darwin/(arm64|universal)\s*$') {
        $version = '1.24.4'
        $asset = "onnxruntime-osx-arm64-$version"
        $digest = '93787795f47e1eee369182e43ed51b9e5da0878ab0346aecf4258979b8bba989'
        $downloadDir = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $downloadDir | Out-Null
        $archive = Join-Path $downloadDir "$asset.tgz"
        $url = "https://github.com/microsoft/onnxruntime/releases/download/v$version/$asset.tgz"
        Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $archive
        if ((Get-FileHash -Algorithm SHA256 -LiteralPath $archive).Hash -ne $digest) {
            throw 'ONNX Runtime archive SHA-256 mismatch.'
        }
        & tar -xzf $archive -C $downloadDir "$asset/lib/libonnxruntime.$version.dylib" "$asset/LICENSE" "$asset/ThirdPartyNotices.txt" "$asset/Privacy.md"
        if ($LASTEXITCODE -ne 0) { throw 'Extracting ONNX Runtime failed.' }

        # Universal builds also need the ARM64 runtime. The Intel slice never loads it.
        $stage = Join-Path $root 'resources/darwin/upscale'
        New-Item -ItemType Directory -Path $stage | Out-Null
        $macRuntimeStage = $stage
        $source = Join-Path $downloadDir $asset
        Copy-Item (Join-Path $source "lib/libonnxruntime.$version.dylib") $stage
        Copy-Item (Join-Path $source 'LICENSE') (Join-Path $stage 'LICENSE-onnxruntime.txt')
        Copy-Item (Join-Path $source 'ThirdPartyNotices.txt') (Join-Path $stage 'ThirdPartyNotices-onnxruntime.txt')
        Copy-Item (Join-Path $source 'Privacy.md') (Join-Path $stage 'Privacy-onnxruntime.md')
    }
    & $go tool mygo build @args
    if ($LASTEXITCODE -ne 0) { throw 'mygo build failed.' }
}
finally {
    if ($macRuntimeStage) { Remove-Item -LiteralPath $macRuntimeStage -Recurse -Force }
    if ($downloadDir) { Remove-Item -LiteralPath $downloadDir -Recurse -Force }
    $env:GOFLAGS = $savedFlags
    Pop-Location
}
