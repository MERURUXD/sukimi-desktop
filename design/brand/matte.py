"""Project the final meshes with a white emission material to recover page coverage."""

import bpy as b
from pathlib import Path
import sys

root = Path(__file__).resolve().parent
sys.path.insert(0, str(root))
import fold
import json

p = json.loads((root / "studio.json").read_text())["59"]
s = fold.studio(p)
s.cycles.samples = 12
s.cycles.use_denoising = False
s.render.dither_intensity = 0
for name in p["pages"]:
    fold.glaze(name, dict(p, **p["layers"][name]))
    tree = s.objects[name].active_material.node_tree
    tree.nodes.clear()
    emit = tree.nodes.new("ShaderNodeEmission")
    tree.links.new(
        emit.outputs[0], tree.nodes.new("ShaderNodeOutputMaterial").inputs[0]
    )
s.render.filepath = str(root.parents[1] / "build/brand/matte.png")
b.ops.render.render(write_still=True)
