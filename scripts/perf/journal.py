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


def log_samples(folder):
    with (folder / "run.log").open(errors="replace") as stream:
        for line in stream:
            yield dict(token.split("=", 1) for token in line.split() if "=" in token)


def write_rounds(folder, fields, rows):
    with (folder / "rounds.csv").open("w", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=fields)
        writer.writeheader()
        writer.writerows(rows)


def fault_rows(folder):
    fields = ("fault before unavailable after health health_during "
              "health_max_us outage_ms markers").split()
    rows = [{key: sample[key] for key in fields} for sample in log_samples(folder)
            if "fault" in sample]
    if (folder / "exit-status").read_text().strip() == "0":
        if [r["fault"] for r in rows] != ["stop", "pause", "crash"]:
            raise ValueError("incomplete fault sequence")
        for i, row in enumerate(rows, 1):
            if (int(row["before"]) < 10 or int(row["unavailable"]) < 10
                    or int(row["after"]) != 100 or int(row["markers"]) != i
                    or not 0 < int(row["health_during"]) <= int(row["health"])
                    or int(row["outage_ms"]) <= 0):
                raise ValueError("invalid fault observation")
    write_rounds(folder, fields, rows)


def soak_rows(folder):
    """Pair each completed load window with its post-drain runtime sample."""
    fields = ("wave start clients elapsed checked req_s p99 p999 max "
              "idle_goroutines base live_heap_bytes gc_total").split()
    pending = {}
    rows = []
    for sample in log_samples(folder):
        if "clients" in sample:
            pending = sample
        if "wave" in sample and pending:
            pending.update(sample)
            rows.append({key: pending[key] for key in fields})
            pending = {}
    if (folder / "exit-status").read_text().strip() == "0":
        if [r["clients"] for r in rows] != ["8", "128", "512", "512", "512", "8"]:
            raise ValueError("incomplete soak sequence")
    write_rounds(folder, fields, rows)


def endurance_rows(folder):
    """Record continuous windows separately from the pre/post probes."""
    fields = ("window start clients elapsed checked req_s p99 p999 max "
              "reconnects goroutines heap_bytes gc_total").split()
    rows = []
    minutes = 0
    verified = 0
    phases = []
    pending = None
    for sample in log_samples(folder):
        if "minutes" in sample:
            minutes = int(sample["minutes"])
        if "verified_reconnects" in sample:
            verified = int(sample["verified_reconnects"])
        if "phase" in sample:
            phases.append(sample["phase"])
        if sample.get("clients") == "480":
            pending = sample
        if "window" in sample and pending:
            pending.update(sample)
            rows.append({key: pending[key] for key in fields})
            pending = None
    if (folder / "exit-status").read_text().strip() == "0":
        if (not 1 <= minutes <= 1440 or len(rows) != 2 * minutes or pending
                or phases != ["before", "drained", "after"]
                or any(int(r["window"]) != i or int(r["checked"]) < 480
                       or int(r["reconnects"]) <= 0 for i, r in enumerate(rows, 1))
                or verified < sum(int(r["reconnects"]) for r in rows)):
            raise ValueError("incomplete endurance sequence")
    write_rounds(folder, fields, rows)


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
    parser.add_argument("--suite", choices=("crud", "overload", "sustained", "soak", "endurance", "faults"), default="crud")
    args = parser.parse_args()
    history = Path(__file__).resolve().parents[2] / "benchmarks/history"
    if args.suite == "soak":
        soak_rows(args.run)
    elif args.suite == "faults":
        fault_rows(args.run)
    elif args.suite == "endurance":
        endurance_rows(args.run)
    rebuild(args.run.resolve().parent, history / f"{args.suite}.csv", args.suite)
