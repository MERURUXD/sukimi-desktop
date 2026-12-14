import numpy as np


def soften(q, name, amount):
    anchor = {"Ivory": [105, 339], "Coral": [119.5, 330], "Clay": [132.5, 323.5]}[name]
    idx = np.argmin(np.linalg.norm(q - anchor, axis=1))
    q = np.roll(q, -idx, axis=0)
    n = round(amount * dict(Ivory=19, Coral=20, Clay=29)[name] / 0.85)
    start, end = q[-n], q[n]
    u = start - q[-n - 1]
    v = end - q[n + 1]
    length = n * 0.85 * dict(Ivory=0.56, Coral=0.68, Clay=0.78)[name]
    a = start + u / np.linalg.norm(u) * length
    b = end + v / np.linalg.norm(v) * length
    t = np.linspace(0, 1, 160)[:, None]
    arc = (
        (1 - t) ** 3 * start
        + 3 * t * (1 - t) ** 2 * a
        + 3 * t * t * (1 - t) * b
        + t**3 * end
    )
    dist = np.r_[0, np.linalg.norm(np.diff(arc, axis=0), axis=1).cumsum()]
    q[np.arange(-n, n + 1)] = np.stack(
        [np.interp(np.linspace(0, dist[-1], 2 * n + 1), dist, x) for x in arc.T], axis=1
    )
    return np.roll(q, idx, axis=0)
