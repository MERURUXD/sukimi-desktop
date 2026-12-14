import bpy as b, numpy as np, json, sys
from mathutils import Vector
from pathlib import Path

root = Path(__file__).resolve().parent
size, samples = 1024, 160


def choose_device():
    p = b.context.preferences.addons["cycles"].preferences
    try:
        p.compute_device_type = "METAL"
        p.refresh_devices()
    except TypeError:
        pass
    gpu = any(d.type == "METAL" for d in p.devices)
    for d in p.devices:
        d.use = d.type == ("METAL" if gpu else "CPU")
    print("Cycles", [(d.name, d.type) for d in p.devices if d.use], flush=True)
    b.context.preferences.filepaths.save_version = 0

    return gpu


def material(name, color, rough, metal=0, ior=0):
    m = b.data.materials.new(name)
    m.use_nodes = True
    tree = m.node_tree
    bs = tree.nodes.get("Principled BSDF")
    bs.inputs["Base Color"].default_value = (*color, 1)
    bs.inputs["Roughness"].default_value = rough
    bs.inputs["Metallic"].default_value = metal
    if ior:
        m["glass"] = True
        bs.inputs["Transmission Weight"].default_value = 1
        bs.inputs["IOR"].default_value = ior
    return m


import math


def studio(p):
    b.ops.wm.read_factory_settings(use_empty=True)
    gpu = choose_device()
    s = b.context.scene
    s.render.engine = "CYCLES"
    c = s.cycles
    c.device = "GPU" if gpu else "CPU"
    if not gpu:
        s.render.compositor_device = "CPU"
    c.samples = samples
    c.max_bounces = 16
    c.transmission_bounces = 12
    c.glossy_bounces = 10
    c.adaptive_threshold = 0.007
    c.use_denoising = True
    c.denoising_input_passes = "RGB_ALBEDO_NORMAL"
    s.render.resolution_x = s.render.resolution_y = size
    s.render.resolution_percentage = 100
    s.render.film_transparent = True
    s.render.image_settings.color_mode = "RGBA"
    s.view_settings.view_transform = "Standard"
    b.ops.object.camera_add(location=(0, 0, 7))
    s.camera = b.context.object
    s.camera.data.type = "ORTHO"
    s.camera.data.ortho_scale = 4
    w = s.world = b.data.worlds.new("Soft vault")
    w.use_nodes = True
    w.cycles.sampling_method = "NONE"
    t = w.node_tree
    add = t.nodes.new
    normal = add("ShaderNodeTexCoord")
    normal.location = (-900, 0)
    # Directional soft boxes subtend different solid angles, independent of camera coordinates.
    energy = None
    for i, (direction, falloff, power) in enumerate(p["lights"]):
        dot = add("ShaderNodeVectorMath")
        dot.operation = "DOT_PRODUCT"
        dot.location = (-650, i * 200)
        t.links.new(normal.outputs["Generated"], dot.inputs[0])
        dot.inputs[1].default_value = Vector(direction).normalized()
        prev = dot.outputs["Value"]
        for j, (op, value) in enumerate(
            [
                ("MAXIMUM", 0),
                ("POWER", falloff),
                ("MULTIPLY", power),
                ("ADD", p["fill"]),
            ]
        ):
            a = add("ShaderNodeMath")
            a.operation = op
            a.location = (-420 + j * 180, 200 * i)
            t.links.new(prev, a.inputs[0])
            if op == "ADD" and energy is not None:
                t.links.new(energy, a.inputs[1])
            else:
                a.inputs[1].default_value = value
            prev = a.outputs[0]
        energy = prev
    bg = t.nodes["Background"]
    bg.location = (360, 0)
    bg.inputs[0].default_value = (1, 1, 1, 1)
    t.nodes["World Output"].location = (610, 0)
    t.links.new(energy, bg.inputs[1])
    for x, y, z, width, height, energy, color in p.get("boxes", []):
        b.ops.object.light_add(type="AREA", location=(x, y, z))
        box = b.context.object
        box.data.shape = "RECTANGLE"
        box.data.size = width
        box.data.size_y = height
        box.data.energy = energy
        box.data.color = color
    return s


def backdrop(p):
    b.ops.mesh.primitive_plane_add(size=4)
    ob = b.context.object
    ob.name = "Artwork"
    m = b.data.materials.new("Flat artwork")
    m.use_nodes = True
    ob.data.materials.append(m)
    t = m.node_tree
    t.nodes.clear()
    tex = t.nodes.new("ShaderNodeTexImage")
    tex.image = b.data.images.load(str(root / p["art"]))
    tex.image.pack()
    tex.image.filepath = "//../" + p["art"]
    tex.location = (-600, 0)
    emit = t.nodes.new("ShaderNodeEmission")
    emit.location = (-260, 150)
    t.links.new(tex.outputs[0], emit.inputs[0])
    transparent = t.nodes.new("ShaderNodeBsdfTransparent")
    transparent.location = (-260, -100)
    mix = t.nodes.new("ShaderNodeMixShader")
    mix.location = (0, 0)
    t.links.new(tex.outputs["Alpha"], mix.inputs[0])
    t.links.new(transparent.outputs[0], mix.inputs[1])
    t.links.new(emit.outputs[0], mix.inputs[2])
    out = t.nodes.new("ShaderNodeOutputMaterial")
    out.location = (200, 0)
    t.links.new(mix.outputs[0], out.inputs[0])


sys.path.insert(0, str(root))
from outline_data import curve, bevel


def source(name):
    path = (
        (root / "source" / (name + ".svg")).read_text().split(' d="M')[1].split(" Z")[0]
    )
    return curve([list(map(float, row.split())) for row in path.split(" C")])


def envelope(q, p):
    t = (q[:, 0] - q[:, 1] - p["center"]) / p["span"]
    return np.maximum(0, 1 - t * t) ** 2


def clay(p):
    # Extend the inner arc beneath the middle sheet without changing the outer silhouette.
    q = source("Clay")
    q = q[: np.argmin(np.linalg.norm(q - [316.6, 161.5], axis=1)) + 1]
    w = envelope(
        q,
        dict(
            p,
            span=p["span"] * p.get("spread", 1),
            center=p["center"] + p.get("offset", 0),
        ),
    )
    start = q - w[:, None] * p["reach"] / np.sqrt(2)
    if p.get("fitted"):
        mid = source("Coral")
        mid = mid[np.argmin(np.linalg.norm(mid - [302.85, 113.1], axis=1)) :]
        d = q[:, 0] - q[:, 1]
        gap = (
            q.sum(1) - np.interp(d, mid[::-1, 0] - mid[::-1, 1], mid[::-1].sum(1))
        ) / np.sqrt(2)
        start = q - (w * np.clip(gap, 6, 13.5) * p["reach"] / 10)[:, None] / np.sqrt(2)
    original = source("Clay")
    original[: len(q)] = start
    return original


def glaze(name, p):
    import bmesh

    q = clay(p) if name == "Clay" else source(name)
    if name == "Coral":
        first = np.argmin(np.linalg.norm(q - [302.85, 113.1], axis=1))
        w = envelope(q, p)
        w[:first] = 0
        q = q + w[:, None] * p["lip"] / np.sqrt(2)
    if p.get("round"):
        from soften import soften

        q = soften(q, name, p["round"])
    for _ in range(3):
        q = (np.roll(q, -1, axis=0) + np.roll(q, 1, axis=0) + 2 * q) / 4
    x, y = q.T
    cx, cy, rx, ry, amp = p["lobe"]
    w = np.exp(-0.5 * (((x - cx) / rx) ** 2 + ((y - cy) / ry) ** 2))
    r, h, back = p["rim"]
    q, n, width = bevel(q, r * (1 + amp * w), p.get("inset", 0))
    z = p["gap"]
    loops = []
    for side in [-1, 1]:
        for a in np.linspace(0, math.pi / 2, 33)[::side]:
            if side == 1 and a == 0:
                continue
            u = 1 - math.cos(a)
            d = width * u
            lift = np.sin(a) ** p.get("power", 1)
            bulge = np.sin(a) * np.cos(a) ** 2
            sag = (
                h * lift
                + bulge * (p.get("twist", 0) * (x - 200) / 130 + w * p.get("rise", 0))
                if side == 1
                else -back * lift + bulge * w * p.get("rear", 0)
            )
            X, Y = (q + n * d[:, None]).T
            loops.append(np.stack((X - 200, 200 - Y, z + back + sag), 1) * 0.01)
    N = len(q)
    verts = np.vstack(loops)
    i = np.arange(len(verts) - N)
    j = i + 1 - (i % N == N - 1) * N
    faces = np.stack([i, j, j + N, i + N], axis=1).tolist()
    faces.extend([list(reversed(range(N))), list(range(len(verts) - N, len(verts)))])
    if p.get("arch"):
        from crown import arch

        faces.pop()
        verts = arch(verts, faces, N, p["arch"])
    mesh = b.data.meshes.new(name)
    mesh.from_pydata(verts.tolist(), [], faces)
    bm = bmesh.new()
    bm.from_mesh(mesh)
    bmesh.ops.recalc_face_normals(bm, faces=list(bm.faces))
    assert all(e.is_manifold and e.is_contiguous for e in bm.edges)
    bm.to_mesh(mesh)
    bm.free()
    mesh.polygons.foreach_set("use_smooth", [True] * len(faces))
    mesh.polygons[64 * N].use_smooth = False
    if not p.get("arch"):
        mesh.polygons[-1].use_smooth = False
    ob = b.data.objects.new(name, mesh)
    b.context.scene.collection.objects.link(ob)
    ink = p["ink"][name]
    m = material(name, ink["color"], ink["rough"], 0, ink["ior"])
    t = m.node_tree
    bs = t.nodes["Principled BSDF"]
    bs.inputs["Transmission Weight"].default_value = ink["trans"]
    dye = t.nodes.new("ShaderNodeVolumeAbsorption")
    dye.location = (0, -600)
    dye.inputs["Color"].default_value = (*ink["absorb"], 1)
    dye.inputs["Density"].default_value = ink["density"]
    t.links.new(dye.outputs[0], t.nodes["Material Output"].inputs["Volume"])
    ob.data.materials.append(m)


if __name__ == "__main__":
    for key, name_out in [("59", "icon"), ("67", "icon-dev")]:
        p = json.loads((root / "studio.json").read_text())[key]
        p["art"] = "source/slate.png"
        s = studio(p)
        backdrop(p)
        for name in p["pages"]:
            params = dict(p, **p["layers"][name])
            glaze(name, params)
        if p.get("link"):
            x, y, z, w, h, power, color = p["link"]
            b.ops.object.light_add(type="AREA", location=(x, y, z))
            box = b.context.object
            box.name = "Coral softbox"
            box.data.shape = "RECTANGLE"
            box.data.size = w
            box.data.size_y = h
            box.data.energy = power
            box.data.color = color
            group = b.data.collections.new("Coral only")
            group.objects.link(s.objects["Coral"])
            box.light_linking.receiver_collection = group
        s.render.filepath = str(root.parents[1] / "resources" / (name_out + ".png"))
        b.ops.render.render(write_still=True)
