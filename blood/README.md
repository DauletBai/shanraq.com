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
```

Specify a compiler location with `make BLOOD=/path/to/blood test`.
The native program prints a checksum of synthetic particle positions.
The Wasm module exports `loom_word(key, millis)`. Read channels 0–3 by
calling it with `(channel << 16) | thread` for threads 0–191. The first
two words pack endpoint coordinates (x low, y high). Divide each coordinate
and the width by 128 for a 400-unit square. The last word is RGBA.
Compare frame 0 with frame 12000 to check the loop.

## Source map

- [Core](core/README.md) contains the clock, input response, geometry and PCM analysis.
- [Loom](examples/loom/src/loom.blood) builds a twelve-second loop without external data.
- [Pulse](src/engine.blood) evaluates a fixed-point field and [mark](src/mark.blood).
  No recordings, private media, editor or third-party datasets are included.

The host owns clocks, buffers and rendering. The library requests no host
capabilities. Retain the [MIT notice](LICENSE) in copies and substantial portions.
