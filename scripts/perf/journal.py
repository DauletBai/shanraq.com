"""Combine local CRUD runs without mixing smoke tests and scored measurements."""
import argparse
import csv
import os
import tempfile
from pathlib import Path


def rebuild(data, out):
    runs = []
    columns = ["run", "mode", "exit_status"]
    for path in sorted(data.glob("jet-crud.*/rounds.csv"), key=lambda p: p.stat().st_mtime_ns):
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
                status = (folder / "exit-status").read_text().strip()
                mode = (folder / "mode.txt").read_text().strip()
                with path.open(newline="") as f:
                    for row in csv.DictReader(f):
                        row.update(run=folder.name, mode=mode, exit_status=status)
                        writer.writerow(row)
        os.replace(tmp.name, out)
    finally:
        Path(tmp.name).unlink(missing_ok=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--run", required=True, type=Path)
    data = parser.parse_args().run.resolve().parent
    rebuild(data, Path(__file__).resolve().parents[2] / "benchmarks/history/crud.csv")
