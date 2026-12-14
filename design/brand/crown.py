import numpy as np
from mathutils.geometry import delaunay_2d_cdt
from mathutils import Vector


def arch(verts, faces, n, height):
    # Triangulate the top with interior support points. Move both cap and bevel continuously.
    ring = verts[-n:, :2]
    low = ring.min(axis=0)
    high = ring.max(axis=0)
    xx, yy = np.meshgrid(*[np.arange(a, b, 0.045) for a, b in zip(low + 0.01, high)])
    points = np.vstack([ring, np.column_stack([xx.ravel(), yy.ravel()])])
    out, _, tri, ids, _, _ = delaunay_2d_cdt(
        [Vector(v) for v in points], [], [list(range(n))], 1, 1e-7
    )
    idx = {}
    interior = []
    for i, g in enumerate(ids):
        if g and g[0] < n:
            idx[i] = len(verts) - n + g[0]
    for face in tri:
        for j in face:
            if j not in idx:
                idx[j] = len(verts) + len(interior)
                interior.append([*out[j], verts[-1, 2]])
        faces.append([idx[j] for j in face])
    verts = np.vstack([verts, interior])
    x, y = ((verts[:, :2] - (low + high) / 2) / ((high - low) * 0.5)).T
    amplitude = np.exp(-1.1 * ((x - 0.08) ** 2 + (y - 0.32) ** 2 + 0.48 * x * y))
    factor = np.clip(
        (verts[:, 2] - verts[:, 2].min()) / (verts[-1, 2] - verts[:, 2].min()), 0, 1
    )
    verts[:, 2] += amplitude * height * factor * 0.01
    return verts
