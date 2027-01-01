"""Build the public source archive from an explicit MIT-only file list."""
from pathlib import Path
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED

root = Path(__file__).resolve().parents[1]
site = root / "cmd/site"
public = root / "blood"
files = (
    "LICENSE", "README.md", "Makefile", "workspace.blood", "package.blood",
    "core/README.md", "core/package.blood", "core/src/audio.blood",
    "core/src/geometry.blood", "core/src/input.blood", "core/src/time.blood",
    "src/engine.blood", "src/mark.blood", "examples/loom/package.blood",
    "examples/loom/src/loom.blood", "examples/loom/src/solar.blood",
)
wasm = (public / "loom.wasm").read_bytes()
if not wasm.startswith(b"\0asm"):
    raise ValueError("Build Loom before packaging")
with ZipFile(site / "static/shanraq-blood.zip", "w") as archive:
    for name in files:
        source = public / name
        if source.resolve() != source:
            raise ValueError(name)
        entry = ZipInfo("shanraq-blood/" + name)
        entry.external_attr = 0o100644 << 16
        archive.writestr(entry, source.read_bytes(), compress_type=ZIP_DEFLATED)
(site / "loom.wasm").write_bytes(wasm)
