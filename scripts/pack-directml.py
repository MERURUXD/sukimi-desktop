"""Pack the Windows runtime and each patched ONNX model independently."""
import argparse
import hashlib
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


def pack(name, files):
    path = args.output / (name + ".zip")
    with ZipFile(path, "w") as archive:
        for member, data in sorted(files.items()):
            if not data:
                raise ValueError(f"Empty file: {member}")
            info = ZipInfo(member)
            info.create_system = 3
            archive.writestr(info, data, compress_type=ZIP_DEFLATED)
    print(path.name, path.stat().st_size, hashlib.sha256(path.read_bytes()).hexdigest())


parser = argparse.ArgumentParser(description=__doc__)
for option in ("ort", "dml", "waifu", "span", "license", "output"):
    parser.add_argument("--" + option, required=True, type=Path)
args = parser.parse_args()
args.output.mkdir(parents=True, exist_ok=True)
native = args.ort / "runtimes/win-x64/native"
pack("directml-runtime-x64", {
    "onnxruntime.dll": (native / "onnxruntime.dll").read_bytes(),
    "onnxruntime_providers_shared.dll": (native / "onnxruntime_providers_shared.dll").read_bytes(),
    "DirectML.dll": (args.dml / "bin/x64-win/DirectML.dll").read_bytes(),
    "LICENSE-onnxruntime.txt": (args.ort / "LICENSE").read_bytes(),
    "ThirdPartyNotices-onnxruntime.txt": (args.ort / "ThirdPartyNotices.txt").read_bytes(),
    "ThirdPartyNotices-DirectML.txt": (args.dml / "ThirdPartyNotices.txt").read_bytes(),
    "LICENSE-DirectML.txt": (args.dml / "LICENSE.txt").read_bytes(),
})
pack("directml-waifu", {
    "models/noise1_scale2x.onnx": args.waifu.read_bytes(),
    "LICENSE-nunif.txt": args.license.read_bytes(),
})
pack("directml-span", {
    "models/ijanai_v3detail_span_2x.onnx": args.span.read_bytes(),
    "LICENSE-IllustrationJaNai.txt": (
        "IllustrationJaNai V3detail SPAN 2x by the-database (opset changed to 17 for DirectML)\n"
        "https://github.com/the-database/MangaJaNai/releases/tag/3.0.0\n"
        "Creative Commons Attribution-NonCommercial 4.0 International (CC BY-NC 4.0)\n"
        "https://creativecommons.org/licenses/by-nc/4.0/\n"
    ).encode(),
})
