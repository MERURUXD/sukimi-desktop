<#
.SYNOPSIS
  Package the Windows x64 DirectML runtime and upscaling models separately.

.DESCRIPTION
  The default runtime uses ONNX Runtime DirectML 1.24.4 and DirectML 1.15.4.
  The balanced default model is Waifu2x V3 Art 2x Noise 1
  (models/noise1_scale2x.onnx, MIT). The fast model is IllustrationJaNai
  V3detail SPAN 2x, patched to opset 17
  (models/ijanai_v3detail_span_2x.onnx, CC BY-NC 4.0).

  Packages go to build/upscale by default. The script prints the filename,
  byte count, and SHA-256 for use in internal/upscale/types.go.

.EXAMPLE
  .\scripts\Build-Waifu2xV3Plugin.ps1 -OnnxPath .\noise1_scale2x.onnx -SpanOnnxPath .\ijanai_v3detail_span_2x_op17.onnx

.EXAMPLE
  .\scripts\Build-Waifu2xV3Plugin.ps1 -PythonExe python -NunifDir .\nunif -ModelPth .\noise1_scale2x.pth -SpanRawOnnxPath .\original-span-opset23.onnx
#>

param(
    [string]$OrtVersion = '1.24.4',
    [string]$DmlVersion = '1.15.4',
    [string]$OnnxPath = '',
    [string]$SpanOnnxPath = '',
    [string]$SpanRawOnnxPath = '',
    [string]$PythonExe = 'python',
    [string]$NunifDir = '',
    [string]$ModelPth = '',
    [string]$OutDir = '',
    [string]$CacheDir = ''
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if (-not $OutDir) {
    $OutDir = Join-Path $root 'build\upscale'
}
if (-not $CacheDir) {
    $CacheDir = Join-Path ([IO.Path]::GetTempPath()) 'sukimi-upscale-directml-pack'
}
New-Item -ItemType Directory -Force -Path $CacheDir, $OutDir | Out-Null

$curl = if ($IsWindows -or $env:OS -eq 'Windows_NT') { 'curl.exe' } else { 'curl' }
# 1. 下载官方 Microsoft.ML.OnnxRuntime.DirectML 与 Microsoft.AI.DirectML NuGet 包
$ortDir = Join-Path $CacheDir "ort-$OrtVersion"
if (-not (Test-Path (Join-Path $ortDir 'runtimes\win-x64\native\onnxruntime.dll'))) {
    $ortPkg = Join-Path $CacheDir "ort-$OrtVersion.zip"
    $ortUrl = "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime.directml/$OrtVersion/microsoft.ml.onnxruntime.directml.$OrtVersion.nupkg"
    Write-Host "Downloading ONNX Runtime DirectML $OrtVersion ..."
    & $curl -fL --retry 3 -o $ortPkg $ortUrl
    if ($LASTEXITCODE -ne 0) { throw "Failed to download $ortUrl" }
    Expand-Archive -Path $ortPkg -DestinationPath $ortDir -Force
    Remove-Item $ortPkg -Force
}

$dmlDir = Join-Path $CacheDir "dml-$DmlVersion"
if (-not (Test-Path (Join-Path $dmlDir 'bin\x64-win\DirectML.dll'))) {
    $dmlPkg = Join-Path $CacheDir "dml-$DmlVersion.zip"
    $dmlUrl = "https://api.nuget.org/v3-flatcontainer/microsoft.ai.directml/$DmlVersion/microsoft.ai.directml.$DmlVersion.nupkg"
    Write-Host "Downloading DirectML $DmlVersion ..."
    & $curl -fL --retry 3 -o $dmlPkg $dmlUrl
    if ($LASTEXITCODE -ne 0) { throw "Failed to download $dmlUrl" }
    Expand-Archive -Path $dmlPkg -DestinationPath $dmlDir -Force
    Remove-Item $dmlPkg -Force
}

# 2. 若未指定现成 Waifu2x V3 ONNX，则从 nagadomi/nunif 的 PyTorch 权重导出并打上 DirectML 兼容补丁
if (-not $OnnxPath) {
    if (-not $NunifDir -or -not $ModelPth) {
        throw 'Provide -OnnxPath, or both -NunifDir and -ModelPth (swin_unet_v3/art/noise1_scale2x.pth).'
    }
    $OnnxPath = Join-Path $CacheDir 'noise1_scale2x.onnx'
    $pyScript = @'
import sys
from pathlib import Path
import numpy as np
import torch
import onnx
from onnx import helper, numpy_helper
from onnxconverter_common import float16

nunif_dir, pth_path, out_path = sys.argv[1], sys.argv[2], sys.argv[3]
sys.path.insert(0, nunif_dir)
import waifu2x.models  # noqa: F401
from nunif.models import load_model

model, *_ = load_model(pth_path)
model = model.to_inference_model().eval()
fp32_tmp = str(Path(out_path).with_suffix('.fp32.tmp.onnx'))
x_dummy = torch.rand(1, 3, 256, 256, dtype=torch.float32)
prog = torch.onnx.export(model, (x_dummy,), input_names=['x'], output_names=['y'], dynamo=True, external_data=False)
prog.save(fp32_tmp)

m = onnx.load(fp32_tmp)
removed_inits = set()
new_nodes = []
replaced = 0
for n in m.graph.node:
    if n.op_type == 'Pad' and len(n.input) >= 2:
        pads_init = next((init for init in m.graph.initializer if init.name == n.input[1]), None)
        if pads_init is not None:
            pads = numpy_helper.to_array(pads_init)
            if (pads < 0).any():
                # 尾部负值 Pad([-16,-16,-16,-16]) 在 DirectML 下会静默输出全零，替换为标准 Slice
                removed_inits.add(n.input[1])
                m.graph.initializer.extend([
                    numpy_helper.from_array(np.array([16, 16], dtype=np.int64), name='crop_starts'),
                    numpy_helper.from_array(np.array([496, 496], dtype=np.int64), name='crop_ends'),
                    numpy_helper.from_array(np.array([2, 3], dtype=np.int64), name='crop_axes'),
                ])
                new_nodes.append(helper.make_node(
                    'Slice',
                    inputs=[n.input[0], 'crop_starts', 'crop_ends', 'crop_axes'],
                    outputs=list(n.output),
                    name='node_crop_slice',
                ))
                replaced += 1
                continue
    new_nodes.append(n)
if replaced != 1:
    raise RuntimeError(f'Expected to replace one Pad node with negative padding; replaced {replaced}')
del m.graph.node[:]
m.graph.node.extend(new_nodes)
kept_inits = [init for init in m.graph.initializer if init.name not in removed_inits]
del m.graph.initializer[:]
m.graph.initializer.extend(kept_inits)
onnx.checker.check_model(m)

m16 = float16.convert_float_to_float16(
    m,
    keep_io_types=True,
    op_block_list=['ConstantOfShape', 'Shape', 'Resize', 'NonZero', 'TopK', 'Range'],
    min_positive_val=1e-7,
    max_finite_val=6e4,
)
onnx.save(m16, out_path)
Path(fp32_tmp).unlink(missing_ok=True)
print('Exported FP16 ONNX:', out_path)
'@
    & $PythonExe -c $pyScript $NunifDir $ModelPth $OnnxPath
    if ($LASTEXITCODE -ne 0) { throw 'Failed to export the Waifu2x V3 ONNX model' }
}

# 3. 准备 IllustrationJaNai V3detail SPAN 2x（将上游 opset 23 降为 opset 17，避免 DirectML 下 Conv 静默回退 CPU）
if (-not $SpanOnnxPath) {
    if (-not $SpanRawOnnxPath) {
        throw 'Provide -SpanOnnxPath (SPAN ONNX patched to opset 17) or -SpanRawOnnxPath (original opset 23 ONNX).'
    }
    $SpanOnnxPath = Join-Path $CacheDir 'ijanai_v3detail_span_2x.onnx'
    $patchSpan = @'
import sys, onnx
m = onnx.load(sys.argv[1])
for op in m.opset_import:
    if op.domain in ('', 'ai.onnx'):
        op.version = 17
onnx.checker.check_model(m)
onnx.save(m, sys.argv[2])
print('Patched SPAN opset 17:', sys.argv[2])
'@
    & $PythonExe -c $patchSpan $SpanRawOnnxPath $SpanOnnxPath
    if ($LASTEXITCODE -ne 0) { throw 'Failed to patch the SPAN ONNX model to opset 17' }
}

if (-not (Test-Path $OnnxPath)) {
    throw "Waifu2x V3 ONNX model not found: $OnnxPath"
}
if (-not (Test-Path $SpanOnnxPath)) {
    throw "IllustrationJaNai SPAN ONNX model not found: $SpanOnnxPath"
}

$license = Join-Path $CacheDir 'LICENSE-nunif.txt'
if ($NunifDir) {
    $license = Join-Path $NunifDir 'LICENSE'
} else {
    & $curl -fL --retry 3 -o $license https://raw.githubusercontent.com/nagadomi/nunif/master/LICENSE
    if ($LASTEXITCODE -ne 0) { throw 'Failed to download the nunif license' }
}
& $PythonExe (Join-Path $PSScriptRoot 'pack-directml.py') --ort $ortDir --dml $dmlDir --waifu $OnnxPath --span $SpanOnnxPath --license $license --output $OutDir
if ($LASTEXITCODE -ne 0) { throw 'Failed to package the DirectML runtime and models' }
