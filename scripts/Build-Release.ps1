# 打包发布版：go tool mygo build，产物在 build/。额外参数原样转给 mygo build。
# mygo.json 没有构建标签的配置项，mygo build 只从 GOFLAGS 读 -tags，所以由本脚本固定加上。
# mygo_nowebview：本应用全是原生界面，去掉 WebView2 后 exe 小约 440 KB，
# 也少了 WebView2Loader.dll 等字符串，未签名的 exe 不易被杀毒软件误判。
# 代价是打开网页的窗口会直接 panic，以后若要嵌网页须先去掉这个标签。

$ErrorActionPreference = 'Stop'
$go = (Get-Command go.exe -CommandType Application | Select-Object -First 1).Source
$root = Split-Path -Parent $PSScriptRoot
$savedFlags = $env:GOFLAGS
Push-Location $root
try {
    $env:GOFLAGS = (@($savedFlags, '-tags=mygo_nowebview') | Where-Object { $_ }) -join ' '
    & $go tool mygo build @args
    if ($LASTEXITCODE -ne 0) { throw 'mygo build failed.' }
}
finally {
    $env:GOFLAGS = $savedFlags
    Pop-Location
}
