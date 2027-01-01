# Shan'raq Blood

An experimental MIT-licensed framework for interactive graphics and audio analysis.
The Blood compiler and the Shan'raq framework are separate projects.

## Run the examples

Use Blood 0.0.28, Make and a native compiler. For WebAssembly, install LLVM
and LLD and set BLOOD_CC and BLOOD_WASM_LD if they are outside the default
search path. Run these commands in the directory containing workspace.blood.

```sh
make test
make pulse
./pulse
make loom
make pulse-wasm
```

Specify a compiler location with `make BLOOD=/path/to/blood test`.
The native program prints a checksum of synthetic particle positions.
The Loom module exports `loom_word(key, millis)`. Read channels 0–3 by
calling it with `(channel << 16) | thread` for threads 0–191. The first
two words pack endpoint coordinates (x low, y high). Divide each coordinate
and the width by 128 for a 400-unit square. The last word is RGBA.
Compare frame 0 with frame 12000 to check the Threads loop.

## Loom gallery

The [gallery](https://shanraq.com/examples/loom) preserves time modulo the destination loop
when you switch tabs. The original Threads scene uses the stroke interface
above and remains the benchmark workload. For continuous curves, use
`(scene << 24) | (path << 16) | sample` as the first argument to `loom_word`.
Use paths 0–31 for Orbit and Bloom and 10–31 for Tide. Samples 0 through 192 give successive packed
points. Read width at 254 and RGBA at 255 using the same units as Threads.

| Scene | Geometry |
| --- | --- |
| 1 · [Orbit](https://shanraq.com/examples/loom#orbit) | Project a tilted ring of twisting loops onto the canvas. |
| 2 · [Bloom](https://shanraq.com/examples/loom#bloom) | Vary the radius seven times per turn and offset adjacent petals. |
| 3 · [Tide](https://shanraq.com/examples/loom#tide) | Draw 22 rows of dots across the viewport. The peaks of the solar loops send ripples through the rows. |

The [Blood source](examples/loom/src/loom.blood) computes all vertices,
widths and colors. The [browser adapter](https://shanraq.com/static/loom.js)
supplies time and draws one scene at a time. Use the left and right arrow
keys on a tab to select its neighbor, or Home and End to jump to either edge.

## The procedural Sun

[Sun](https://shanraq.com/examples/loom#sun) and Tide share the renderer in
[solar.blood](examples/loom/src/solar.blood). The orthographic camera samples a rotating
sphere. Plasma arches are bundles of 3D filaments. Depth testing hides
the segments behind the disc. This is an artistic illustration of the
[Sun](https://science.nasa.gov/sun/facts/). One rotation takes 180 seconds,
with five 36-second cycles of activity. These are display times.

After instantiation call `__wasm_call_ctors()`. Use 64 ≤ n ≤ 2160 and
reserve two separate buffers with `blood_alloc(bytes, 16)`. The map needs
`12*n*n` bytes for the longitude atlas and corona. Output needs `4*n*n`.

1. Call `loom_field(n, firstRow, endRow, mapPtr, 3*n*n)` for all rows once.
   The end is exclusive. A successful call returns the end row.
2. Call `loom_sun(n, milliseconds, turn, mapPtr, 3*n*n, outPtr, n*n)`
   for each frame. The camera offset is in thousandths of a turn. Success
   returns n. Both exports return zero on invalid dimensions or short buffers.
3. Read straight RGBA bytes from outPtr and composite over black. The
   preview adapts to the display up to 720p. The 4K export computes a new
   2160-square render and centers it on a 3840 × 2160 canvas at the selected
   time and rotation. The Sun and Tide return to frame zero at 180000 ms.

Tide uses the default camera. Call `loom_dot(row, column, intervals, span, ms)`
for rows 10–31 and columns 0 through intervals inclusive (1–2048 intervals).
Span is the viewport width at a height of 400 units. The packed x and y
coordinates each span 0–51200. Scale them independently to the viewport.
Use the viewport height to scale the diameter and the solar disc.
 Each pulse starts at a prominence maximum.
The renderer reconstructs the position at emission, then applies a signed,
attenuated displacement according to distance and travel time. Only the
dots move. This artistic coupling is deterministic even after a seek.

## Pulse in the browser

Move the pointer across a strand in the [live example](https://shanraq.com/blood).
The [walkthrough](https://shanraq.com/blood/docs#pulse) explains the test
`Pulse at the first peak` in `src/engine.blood`. Run it with `make test`.
Build the calculation with `make pulse-wasm`. The browser adapter and SVG
assets are on the website, separate from this source archive.

The `pulse.wasm` export `pulse_eval(key, value)` accepts two unsigned 32-bit
words. Use the keys below to follow a frame in the
[browser adapter](https://shanraq.com/static/flow.js).

| Key | Value | Result |
| --- | --- | --- |
| `0xeb000000` | Elapsed logo cycles × 10000, modulo 80000 | Distance in bits 0–15 and brightness in 16–23 |
| `0x40000000 + id` | Distance | Progress in bits 0–11 and depth in 24–31 |
| `0xe9000000` | Width in CSS pixels | Radius in CSS pixels |
| `0xc0000000` | Elapsed milliseconds | Fraction of pointer movement in units of 1/65536 |
| `0xf0000000 OR state` | Milliseconds in bits 0–15 and contact flag in bit 16 | Next state, initially zero. The low byte is intensity |
| `0xea000000 OR intensity` | Packed point relative to cursor | Packed [repulsion offsets](core/README.md) |

Only the tracer phase repeats after eight logo cycles. The strands rotate
on a separate 60-second period derived from the same elapsed time.

## Source map

- [Core](core/README.md) contains the clock, input response, geometry and PCM analysis.
- [Loom](examples/loom/src/loom.blood) builds looping animations without external data.
- [Pulse](src/engine.blood) evaluates a fixed-point field and [mark](src/mark.blood).
  No recordings, private media, editor or third-party datasets are included.

The host owns clocks, buffers and rendering. The library requests no host
capabilities. Retain the [MIT notice](LICENSE) in copies and substantial portions.
