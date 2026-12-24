"""Summarize one complete overload run, keeping the two dependencies separate."""
import csv
import sys
from itertools import product
from pathlib import Path
from statistics import median


PROFILES = ("memory", "postgres")
POLICIES = ("fixed", "adaptive")
PREDICT = ("adaptive", "wait", "predict")
OFFERED = {"normal": 2000, "burst": 4800, "recovery": 3000}
POOL = ("acquires", "empty_acquires", "acquire_ns", "empty_wait_ns")


def check_pool(row, operations):
    if not all(k in row for k in POOL):
        raise ValueError("missing pool counters")
    acquired, empty, elapsed, wait = (int(row[k]) for k in POOL)
    if not (acquired == (operations if row["profile"] == "postgres" else 0)
            and 0 <= empty <= acquired and min(elapsed, wait) >= 0
            and (acquired or not elapsed) and (empty or not wait)):
        raise ValueError("inconsistent pool counters")


def pool_summary(rows):
    count, empty, elapsed, wait = (sum(int(r[k]) for r in rows) for k in POOL)
    return [count, empty, f"{elapsed/count/1000:.3f}", f"{wait/empty/1000:.3f}" if empty else "-"]


def method_samples(row, cycles, clients):
    n = int(row["sample_cycles"])
    latency = [int(row[m + "_p99_us"]) for m in ("post", "get", "put", "delete")]
    if not (cycles <= 16 * n <= cycles + clients * 15 and min(latency) > 0):
        raise ValueError("inconsistent CRUD samples")
    return n, latency


def sustained(folder, predictive=False):
    samples = []
    pools = []
    policies = PREDICT if predictive else POLICIES
    expected = set(product(PROFILES, policies, range(3 if predictive else 2)))
    duration = 8 if predictive else 20
    lines = [
        "Eight connected workers, five HTTP requests per verified cycle. Warm-up excluded.",
        "",
        "|Profile|Policy|Round|Cycles|Requests/s|Cycle p99 ms|Cycle p99.9 ms|Increases|Decreases|",
        "|---|---|---:|---:|---:|---:|---:|---:|---:|",
    ]
    with (folder / "rounds.csv").open(newline="") as f:
        for row in csv.DictReader(f):
            key = row["profile"], row["policy"], int(row["round"])
            if key not in expected:
                raise ValueError(f"unexpected or duplicate row {key}")
            expected.remove(key)
            cycles, seconds = int(row["cycles"]), float(row["seconds"])
            p99, p999 = int(row["cycle_p99_us"]), int(row["cycle_p999_us"])
            up, down = int(row["increases"]), int(row["decreases"])
            rate = float(row["ops_s"])
            if not (int(row["connections"]) == 8 and seconds >= duration and cycles > 0
                    and 0 < rate and abs(rate - cycles * 5 / seconds) <= 0.05
                    and 0 < p99 <= p999 and min(up, down) >= 0
                    and (row["policy"] != "fixed" or up == down == 0)):
                raise ValueError(f"inconsistent measurements {key}")
            cells = [*key, cycles, f"{rate:.2f}", f"{p99/1000:.3f}", f"{p999/1000:.3f}", up, down]
            lines.append("|" + "|".join(map(str, cells)) + "|")
            if predictive:
                check_pool(row, cycles * 5)
                if row["profile"] == "postgres":
                    pools.append([key[1], key[2], *pool_summary([row])])
                n, latency = method_samples(row, cycles, 8)
                samples.append([*key, n, *latency])
    if expected:
        raise ValueError("missing CRUD rounds")
    if predictive:
        lines.extend(["", "Client p99 in µs, one cycle in 16 per worker. Both reads count.",
                      "", "|Profile|Policy|Round|Sample cycles|POST|GET|PUT|DELETE|",
                      "|---|---|---:|---:|---:|---:|---:|---:|"])
        lines.extend("|" + "|".join(map(str, s)) + "|" for s in samples)
        lines.extend(["", "PostgreSQL pool, excluding warm-up.", "",
                      "|Policy|Round|Acquires|Empty|Mean acquire µs|Mean wait when empty µs|",
                      "|---|---:|---:|---:|---:|---:|"])
        lines.extend("|" + "|".join(map(str, s)) + "|" for s in pools)
    return "\n".join(lines) + "\n"


CLIENTS = (8, 32, 64, 128)
GRID = (("memory", "control"), ("postgres", "cached"), ("postgres", "named"))
BATCH = (("postgres", "serial"), ("postgres", "set"))
SCHEDULE = (("postgres", "direct"), ("postgres", "gate8"))


def database_grid(folder, batch, schedule=False):
    paths = SCHEDULE if schedule else BATCH if batch else GRID
    duration, requests = (4, 1) if batch else (5, 5)
    expected = set(product(paths, CLIENTS, range(4)))
    rows = {}
    with (folder / "rounds.csv").open(newline="") as f:
        for r in csv.DictReader(f):
            path = r["profile"], r["policy"]
            n = int(r["connections"])
            key = path, n, int(r["round"])
            if key not in expected:
                raise ValueError(f"unexpected or duplicate trial {key}")
            expected.remove(key)
            cycles, elapsed = int(r["cycles"]), float(r["seconds"])
            rate = float(r["ops_s"])
            p99, p999 = int(r["cycle_p99_us"]), int(r["cycle_p999_us"])
            if not (cycles > 0 and duration <= elapsed < duration + 3
                    and rate > 0 and abs(rate - cycles * requests / elapsed) <= 0.05
                    and 0 < p99 <= p999 and int(r["increases"]) == int(r["decreases"]) == 0):
                raise ValueError(f"inconsistent trial {key}")
            check_pool(r, cycles * requests)
            if schedule and int(r.get("admission_ns", "-1")) < 0:
                raise ValueError("missing admission timing")
            if not batch:
                method_samples(r, cycles, n)
            rows[key] = r
    if expected:
        raise ValueError("incomplete database grid")
    if schedule:
        order = [(path, n, i) for i in range(4)
                 for n in CLIENTS[i:] + CLIENTS[:i]
                 for path in (paths[::-1] if i in (1, 2) else paths)]
        if list(rows) != order:
            raise ValueError("unexpected trial rotation")
    unit = "Transactions/s" if batch else "Requests/s"
    extra = "" if batch else "POST µs|GET µs|PUT µs|DELETE µs|"
    if schedule:
        extra = "Admission µs|Acquire µs|Combined µs|"
    lines = [
        "One POST per transaction, eight inserts, eight updates and eight deletes."
        if batch else "Five requests per cycle, including two reads. Method p99 samples one cycle in 16.",
        "Medians of four rounds. Paired change uses the first PostgreSQL policy at the same concurrency.",
        "Pool wait is the mean across acquisitions that found an empty pool.", "",
        f"|Clients|Profile|Policy|{unit}|Paired change|Wins|Cycle p99 ms|Cycle p99.9 ms|Empty %|Wait µs|"
        + extra,
        "|---:|---|---|" + "---:|" * (7 + extra.count("|")),
    ]
    if schedule:
        lines[3:3] = ["Admission and acquisition are means across all jobs. Combined includes both, before SQL."]
    for n, path in product(CLIENTS, paths):
        series = [rows[path, n, i] for i in range(4)]
        def mid(field):
            return median(float(r[field]) for r in series)
        change = wins = empty = wait = "-"
        if path == paths[-1]:
            delta = [100 * (float(r["ops_s"]) / float(rows[paths[-2], n, i]["ops_s"]) - 1)
                     for i, r in enumerate(series)]
            change, wins = f"{median(delta):+.2f}%", f"{sum(d > 0 for d in delta)}/4"
        if path[0] == "postgres":
            count, queued, _, wait = pool_summary(series)
            empty = f"{100 * queued / count:.2f}"
        cells = [n, *path, f"{mid('ops_s'):.2f}", change, wins,
                 f"{mid('cycle_p99_us')/1000:.3f}", f"{mid('cycle_p999_us')/1000:.3f}", empty, wait]
        if schedule:
            admission, acquire = [sum(int(r[k]) for r in series) / count / 1000
                                  for k in ("admission_ns", "acquire_ns")]
            cells.extend(f"{v:.3f}" for v in (admission, acquire, admission + acquire))
        if not batch:
            cells.extend(mid(m + "_p99_us") for m in ("post", "get", "put", "delete"))
        lines.append("|" + "|".join(map(str, cells)) + "|")
    return "\n".join(lines) + "\n"


def summarize(folder):
    if (folder / "exit-status").read_text().strip() != "0":
        raise ValueError("incomplete run")
    mode = folder / "mode.txt"
    name = mode.read_text().strip() if mode.exists() else ""
    if name == "db-schedule":
        return database_grid(folder, True, schedule=True)
    if name in ("db-grid", "db-batch"):
        return database_grid(folder, name == "db-batch")
    if name in ("isolated-crud-8", "predict-crud"):
        return sustained(folder, name == "predict-crud")
    predictive = name in ("predict-spikes", "predict-load")
    spikes = name in ("isolated-spikes-4-3ms", "predict-spikes")
    phases = {"spikes": 2000} if spikes else OFFERED
    waiting = spikes or name == "isolated-wait-4-3ms"
    isolated = name in ("isolated-wait-4-3ms", "isolated-1200")
    policies = ("adaptive", "wait") if waiting else POLICIES
    rounds = 4
    if predictive:
        policies, waiting, isolated = PREDICT, True, not spikes
        rounds = 6 if spikes else 3
        if spikes:
            phases = {"spikes": 2000, "slower": 2000}
    rows = {}
    expected = set(product(PROFILES, policies, phases, range(rounds)))
    with (folder / "rounds.csv").open(newline="") as f:
        reader = csv.DictReader(f)
        split = "refused_at_max" in (reader.fieldnames or [])
        pool = "acquires" in (reader.fieldnames or [])
        if waiting and (not split or "admitted_after_wait" not in reader.fieldnames):
            raise ValueError("missing wait counters")
        if predictive and "rejected_by_prediction" not in reader.fieldnames:
            raise ValueError("missing prediction counters")
        for row in reader:
            phase = row["phase"]
            key = row["profile"], row["policy"], phase, int(row["round"])
            if key not in expected or key in rows:
                raise ValueError(f"unexpected or duplicate row {key}")
            n = phases[phase]
            if pool or name == "predict-load":
                check_pool(row, int(row["ok"]))
            r = {k: int(v) for k, v in row.items() if k not in ("profile", "policy", "phase")}
            if not (r["offered"] == n == r["ok"] + r["refused"]
                    and 0 < r["ok"] <= n and 0 <= r["within_12ms"] <= r["ok"]
                    and r["health"] == n // 50 and 0 < r["p99_us"] <= r["p999_us"]
                    and r["send_p99_us"] >= 0 and 2 <= r["limit"] <= 16):
                raise ValueError(f"inconsistent measurements {key}")
            if row["policy"] == "fixed" and (r["limit"] != 16 or r["increases"] or r["decreases"]):
                raise ValueError(f"fixed control changed {key}")
            if split and (not 0 <= r["refused_at_max"] <= r["refused"]
                          or (row["policy"] == "fixed" and r["refused_at_max"] != r["refused"])):
                raise ValueError(f"invalid refusal breakdown {key}")
            if not 0 <= r.get("admitted_after_wait", 0) <= (r["ok"] if row["policy"] in ("wait", "predict") else 0):
                raise ValueError(f"invalid wait count {key}")
            if not 0 <= r.get("rejected_by_prediction", 0) <= (r["refused_at_max"] if row["policy"] == "predict" else 0):
                raise ValueError(f"invalid prediction count {key}")
            if phase == "burst" and not r["refused"]:
                raise ValueError(f"no overload observed {key}")
            if isolated:
                rate = 1200 if phase == "burst" else 1000
                if not 0 <= r["refused_first_250ms"] <= min(r["refused"], rate // 4):
                    raise ValueError(f"invalid early refusal count {key}")
                first = r["first_100_ms"]
                if first != -1 and not 100000 // rate <= first <= n * 1000 // rate:
                    raise ValueError(f"invalid success streak {key}")
            rows[key] = r
    if rows.keys() != expected:
        raise ValueError("missing rounds")
    lines = [
        f"Counts are totals of {rounds} rounds. Latencies are medians of per-round percentiles in ms.",
        "Only successful work requests contribute to response percentiles. Dispatch lag covers all work.",
        "",
        "|Profile|Phase|Policy|Offered|200|503|Within 12 ms|p99|p99.9|Dispatch p99|Health 200|",
        "|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|",
    ]
    for profile, phase, policy in product(PROFILES, phases, policies):
        group = [rows[profile, policy, phase, i] for i in range(rounds)]
        counts = [sum(r[k] for r in group) for k in ("offered", "ok", "refused", "within_12ms")]
        times = [f"{median(r[k] for r in group)/1000:.3f}" for k in ("p99_us", "p999_us", "send_p99_us")]
        cells = [profile, phase, policy, *counts, *times, sum(r["health"] for r in group)]
        lines.append("|" + "|".join(map(str, cells)) + "|")
    if spikes:
        lines.insert(0, "Every 20 ms, schedule 16 requests together and four more 5 ms later.")
    if predictive:
        if spikes:
            lines.insert(1, "Dependency delay changes from 6 ms to 8 ms in the slower phase.")
        lines.extend([
            "", "All use limits 2–16. Both queues allow four requests for up to 3 ms.",
            "", "|Profile|Phase|Policy|Admitted after waiting|Refused by prediction|",
            "|---|---|---|---:|---:|",
        ])
        for profile, phase, policy in product(PROFILES, phases, policies):
            group = [rows[profile, policy, phase, i] for i in range(rounds)]
            waited = sum(r["admitted_after_wait"] for r in group)
            veto = sum(r["rejected_by_prediction"] for r in group)
            lines.append(f"|{profile}|{phase}|{policy}|{waited}|{veto}|")
        if pool:
            lines.extend(["", "PostgreSQL pool, across all rounds.", "",
                          "|Phase|Policy|Acquires|Empty|Mean acquire µs|Mean wait when empty µs|",
                          "|---|---|---:|---:|---:|---:|"])
            for phase, policy in product(phases, policies):
                group = [rows["postgres", policy, phase, i] for i in range(rounds)]
                cells = [phase, policy, *pool_summary(group)]
                lines.append("|" + "|".join(map(str, cells)) + "|")
    elif waiting:
        lines.extend([
            "", "Both policies use the same adaptive limits. Only wait allows four queued requests for up to 3 ms.",
            "", "|Profile|Phase|Admitted after waiting|", "|---|---|---:|",
        ])
        for profile, phase in product(PROFILES, phases):
            count = sum(rows[profile, "wait", phase, i]["admitted_after_wait"] for i in range(rounds))
            lines.append(f"|{profile}|{phase}|{count}|")
    if split:
        lines.extend([
            "", "Local 503 responses by admission limit at the time of refusal.",
            "A refusal below the ceiling does not prove spare downstream capacity.",
            "",
            "|Profile|Phase|Policy|At maximum|Below maximum|",
            "|---|---|---|---:|---:|",
        ])
        for profile, phase, policy in product(PROFILES, phases, policies):
            group = [rows[profile, policy, phase, i] for i in range(rounds)]
            ceiling = sum(r["refused_at_max"] for r in group)
            below = sum(r["refused"] for r in group) - ceiling
            lines.append(f"|{profile}|{phase}|{policy}|{ceiling}|{below}|")
    if isolated:
        lines.extend([
            "", "Recovery after the competing load ends. The streak reports scheduled arrival time",
            "at the end of the first 100 consecutive successful requests. A dash means no such streak.",
            "", "|Profile|Policy|503 in first 250 ms|503 later|Streak per round (ms)|",
            "|---|---|---:|---:|---|",
        ])
        for profile, policy in product(PROFILES, policies):
            group = [rows[profile, policy, "recovery", i] for i in range(rounds)]
            first = sum(r["refused_first_250ms"] for r in group)
            later = sum(r["refused"] for r in group) - first
            streaks = ", ".join(str(r["first_100_ms"]) if r["first_100_ms"] >= 0 else "-" for r in group)
            lines.append(f"|{profile}|{policy}|{first}|{later}|{streaks}|")
        lines.extend([
            "", f"Worst dispatch p99 across {rounds} rounds in each phase (ms).",
            "Dispatch includes generator scheduling delay before any request goes on the wire.",
            "",
            "|Profile|Policy|Normal|Burst|Recovery|",
            "|---|---|---:|---:|---:|",
        ])
        for profile, policy in product(PROFILES, policies):
            worst = [max(rows[profile, policy, phase, i]["send_p99_us"] for i in range(rounds))
                     for phase in OFFERED]
            cells = [profile, policy, *(f"{v/1000:.3f}" for v in worst)]
            lines.append("|" + "|".join(cells) + "|")
    return "\n".join(lines) + "\n"


if __name__ == "__main__":
    run = Path(sys.argv[1])
    report = summarize(run)
    (run / "summary.md").write_text(report)
    print(report)
