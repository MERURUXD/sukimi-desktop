import numpy as np


def curve(path):
    pts = []
    a = np.array(path[0])
    for seg in path[1:]:
        u, v, w = np.array(seg).reshape(3, 2)
        t = np.linspace(0, 1, 301)[:, None]
        pts.extend(
            (1 - t) ** 3 * a
            + 3 * t * (1 - t) ** 2 * u
            + 3 * t * t * (1 - t) * v
            + t**3 * w
        )
        a = w
    pts = np.array(pts)
    assert np.allclose(pts[0], pts[-1])
    s = np.r_[0, np.linalg.norm(np.diff(pts, axis=0), axis=1).cumsum()]
    return np.array([np.interp(np.arange(0, s[-1], 0.85), s, q) for q in pts.T]).T


def bevel(xy, r, inset=0):
    # Limit the bevel by the radius of an interior tangent disk at each sample.
    roll = lambda x, i: np.roll(x, i, axis=0)
    t = roll(xy, -1) - roll(xy, 1)
    n = np.column_stack((-t[:, 1], t[:, 0])) / np.linalg.norm(t, axis=1)[:, None]
    if np.mean((xy - xy.mean(0)) * n) > 0:
        n = -n
    widths = []
    for i in range(0, len(xy), 128):
        a = xy[None, :, :] - xy[i : i + 128, None, :]
        d = (a * n[i : i + 128, None, :]).sum(2)
        widths.extend(
            np.min(np.where(d > 1e-6, (a * a).sum(2) / (2 * d + 1e-12), 1e6), axis=1)
        )
    limit = 0.69 * np.array(widths)
    width = np.minimum(r, limit)
    for _ in range(6):
        width = np.minimum(limit, (roll(width, 1) + 2 * width + roll(width, -1)) / 4)
    delta = np.minimum(inset, limit * 0.68)
    xy = xy + n * delta[:, None]
    width = np.minimum(width, limit * (0.83 if inset else 1) - delta)
    return xy, n, width
