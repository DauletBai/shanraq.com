"""Keep a separate local journal per suite, including failed attempts."""
import argparse
import csv
import os
import tempfile
from pathlib import Path


def host_samples(folder):
    """Record sampled power and pressure without guessing between samples."""
    sources = set()
    pressure = []
    for name in ("resources.log", "host.txt", "run.log"):
        path = folder / name
        if not path.is_file():
            continue
        with path.open(errors="replace") as stream:
            for line in stream:
                if line.startswith("Now drawing from "):
                    sources.add(line.removeprefix("Now drawing from ").strip().strip("'"))
                if line.startswith("kern.memorystatus_vm_pressure_level:"):
                    level = line.partition(":")[2].strip()
                    if level.isdigit():
                        pressure.append(int(level))
    power = next(iter(sources)) if len(sources) == 1 else "mixed" if sources else "unknown"
    return dict(sampled_power=power, peak_pressure=max(pressure, default=""))


def rebuild(data, out, suite="crud"):
    runs = []
    columns = ["run", "mode", "exit_status", "sampled_power", "peak_pressure"]
    for path in sorted(data.glob(f"jet-{suite}.*/rounds.csv"), key=lambda p: p.stat().st_mtime_ns):
        folder = path.parent
        if not (folder / "exit-status").is_file():
            continue
        with path.open(newline="") as f:
            for name in next(csv.reader(f), []):
                if name not in columns:
                    columns.append(name)
        runs.append(path)
    out.parent.mkdir(exist_ok=True, parents=True)
    tmp = tempfile.NamedTemporaryFile("w", dir=out.parent, newline="", delete=False)
    try:
        with tmp:
            writer = csv.DictWriter(tmp, fieldnames=columns)
            writer.writeheader()
            for path in runs:
                folder = path.parent
                samples = host_samples(folder)
                status = (folder / "exit-status").read_text().strip()
                mode = (folder / "mode.txt").read_text().strip()
                with path.open(newline="") as f:
                    for row in csv.DictReader(f):
                        row.update(run=folder.name, mode=mode, exit_status=status, **samples)
                        writer.writerow(row)
        os.replace(tmp.name, out)
    finally:
        Path(tmp.name).unlink(missing_ok=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--run", required=True, type=Path)
    parser.add_argument("--suite", choices=("crud", "overload", "sustained"), default="crud")
    args = parser.parse_args()
    history = Path(__file__).resolve().parents[2] / "benchmarks/history"
    rebuild(args.run.resolve().parent, history / f"{args.suite}.csv", args.suite)
