"""Build the animated hero from the original, reduced-motion SVG."""
from math import cos, pi, sin
from pathlib import Path
import re

static = Path(__file__).resolve().parents[1] / "cmd/site/static"
svg = (static / "waves-still.svg").read_text()
pattern = re.compile(r'    <path d="([^"]+)"/>')
paths = pattern.findall(svg)
lines = [[int(v) for v in re.findall(r'-?\d+', d)] for d in paths]

# Each original path holds two cubic splines. The control points nearest
# the centre stay pinned. At each x the strands rotate about the midline.
# Quarter-turn offsets follow the twist from the centre towards either edge.
depth = [0, 145, 116, 23, -24, -12, 0, 0, -12, -24, 23, 116, 145, 0]


def frame(i, step):
    if step in (0, 8):
        return paths[i]
    if step == 4:
        return paths[-1-i]
    angle = step * pi / 4
    strand = 2 * i / (len(lines)-1) - 1
    points = []
    for j, (x, y) in enumerate(zip(lines[i][::2], lines[i][1::2])):
        other_x, opposite = lines[-1-i][2*j:2*j+2]
        x = round(x + (other_x - x) * (1 - cos(angle)) / 2)
        mid = (y + opposite) / 2
        # Opposite winding on the right, whose coordinates run inside-out.
        twist = -depth[j] * (strand + 0.12 * cos(pi * strand / 2))
        offset = (y - mid) * cos(angle) + twist * sin(angle)
        points.append(f"{x} {round(mid + offset)}")
    return ''.join('M' + points[k] + 'C' + ' '.join(points[k+1:k+7]) for k in (0, 7))


def animated(i):
    values = ';\n        '.join(frame(i, k) for k in range(9))
    return f'''    <path d="{paths[i]}">
      <animate attributeName="d" dur="60s" repeatCount="indefinite" values="
        {values}"/>
    </path>'''


it = iter(range(len(paths)))
result = pattern.sub(lambda m: animated(next(it)), svg)
(static / "waves.svg").write_text(result)
