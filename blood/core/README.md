# Shan'raq Blood core

`shanraq` is a local Blood library with no host capabilities. In a sibling workspace member, add `Dep { name: "shanraq", caps: [] }` under `deps`. The package has no dependency on the demo, a browser, the ECG recording or a window system.

## Frame ownership

The host supplies elapsed time and input events. Retain one clock position per animation and one response word per pointer. Pass zero elapsed time on resume. Do not accumulate displacements in the particle buffer. Use the current trajectory and apply the field to the displayed position once per frame.

```blood
let t = shanraq.time.advance(990, 25, 1000)
let state = shanraq.input.transition(0, true, 16)
let line = shanraq.geometry.Segment {
    a: shanraq.geometry.Point { x: 0, y: 0 },
    b: shanraq.geometry.Point { x: 400, y: 240 }
}
let midpoint = line.at(1, 2)
```

- `time.advance` handles any unsigned delta, wraps at the specified period and returns zero for a disabled clock. `time.playback_rate` accepts rates and half-speed steps and rounds once. `wave` and `fade` provide periodic and bounded interpolation.
- `input.transition` receives the last response, active flag and milliseconds. Its low byte is the new intensity. `input.follow` returns the cursor interpolation fraction in units of 1/65536. `input.field` takes a particle ID, intensity and cursor-relative coordinates. Encode each component in units of 1/256 radius with bias 256, x in the low 10 bits and y in the next 10. The result contains two 11-bit offsets biased by 1024 and the local intensity above bit 21.
- `input.repel` keeps connected paths continuous under a pointer. Pass the low byte of the transition state and two 16-bit coordinates relative to the pointer, x first. Each axis uses 2048 units per radius with a bias of 2048. Skip points outside the radius before packing. Decode the returned offsets with the same bias and scale, then apply them to both the path and its tracers.
- `geometry.Point` stores two unsigned 16-bit coordinates. `Segment.at` samples a clamped position. `Segment.dash` clips a dash to a specified length and returns an optional segment. The caller supplies the path length before scaling.

## Bounded presentation

A scene can return `Stroke.word(channel)` directly to the renderer. Channels 0 and 1 pack each endpoint as x in the low 16 bits and y in the high 16 bits. Channel 2 is the width, zero for an unused slot. Channel 3 is RGBA with red in the high byte. Hosts use rounded caps. Living Pulse and Loom use 128 units per design pixel in a 400 × 400 square.

The core owns no frame heap, platform handles or global mutable state. The renderer owns its surfaces, caches and buffers. Living Pulse uses 30 stroke slots and Loom uses 192. Each slot can be consumed immediately without collecting a display list. These counts and dispatch keys belong to the examples, not the public Blood types.

See [Loom](../examples/loom/src/loom.blood) for a second consumer. Run `make test` from the workspace root for the library, Loom and the synthetic pulse kernel.

## Sound and animation

- `geometry.Cubic.at` uses de Casteljau interpolation of four points. Position and span have the same meaning as in `Segment.at`.
- `audio.scan` expects a pair of equal, finite 48 kHz PCM slices scaled to ±1. Reuse the mono slice as both channels. Keep seven zero-initialized floats per stream. Each call processes at most 48,000 samples per channel. Send multiples of 480 except for the last block. Supply room for one word per 480 samples rounded up. Zero means empty or invalid input.
- `audio.tempo` estimates one global pulse from 400–60,000 words. Zero means there is no confident estimate. `audio.at` reads the trailing envelope at an absolute millisecond using at most 24 words. Bytes from least significant to most significant give bass, midrange, high frequencies and attack.
