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
Compare frame 0 with frame 12000 to check the loop.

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
- [Loom](examples/loom/src/loom.blood) builds a twelve-second loop without external data.
- [Pulse](src/engine.blood) evaluates a fixed-point field and [mark](src/mark.blood).
  No recordings, private media, editor or third-party datasets are included.

The host owns clocks, buffers and rendering. The library requests no host
capabilities. Retain the [MIT notice](LICENSE) in copies and substantial portions.
