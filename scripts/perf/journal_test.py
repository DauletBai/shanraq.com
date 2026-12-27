import csv
import tempfile
import unittest
from pathlib import Path

import journal


class JournalTest(unittest.TestCase):
    def test_faults_require_continuity_and_persistence(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            log = folder / "run.log"
            (folder / "exit-status").write_text("0")
            line = ("fault={} before=12 unavailable=16 after=100 health=42 "
                    "health_during=9 health_max_us=850 outage_ms=510 markers={}\n")
            good = "".join(line.format(f, i) for i, f in enumerate(["stop", "pause", "crash"], 1))
            for bad in (good.replace("crash", "pause"), good.replace("after=100", "after=99"),
                        good.replace("health_during=9", "health_during=0"),
                        good.replace("markers=3", "markers=2")):
                log.write_text(bad)
                with self.assertRaises(ValueError):
                    journal.fault_rows(folder)
            log.write_text(good)
            journal.fault_rows(folder)
            with (folder / "rounds.csv").open() as stream:
                self.assertEqual([r["markers"] for r in csv.DictReader(stream)], ["1", "2", "3"])

    def test_continuous_windows_need_reconnects_and_drain(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            log = folder / "run.log"
            status = folder / "exit-status"
            window = ("start=now clients=480 elapsed=30s checked=900 "
                      "req_s=30 p99=<1ms p999=<5ms max=8ms\n"
                      "window={} reconnects=300 goroutines=484 heap_bytes=123 gc_total=17\n")
            prefix = "minutes=1 base=3\nclients=8\nphase=before\n"
            suffix = "verified_reconnects=600\nphase=drained\nclients=8\nphase=after\n"
            good = prefix + window.format(1) + window.format(2) + suffix
            status.write_text("0")
            for bad in (good.replace("window=2", "window=1"),
                        good.replace("reconnects=300", "reconnects=0"),
                        good.replace("phase=drained", ""),
                        good.replace("verified_reconnects=600", "verified_reconnects=599")):
                log.write_text(bad)
                with self.assertRaises(ValueError):
                    journal.endurance_rows(folder)
            log.write_text(good)
            journal.endurance_rows(folder)
            with (folder / "rounds.csv").open() as stream:
                self.assertEqual([r["window"] for r in csv.DictReader(stream)], ["1", "2"])
            status.write_text("1")
            log.write_text(prefix + window.format(1))
            journal.endurance_rows(folder)
            with (folder / "rounds.csv").open() as stream:
                self.assertEqual(len(list(csv.DictReader(stream))), 1)

    def test_soak_requires_complete_waves_on_success(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            log = folder / "run.log"
            status = folder / "exit-status"
            wave = ("soak_test.go:1: start=now clients={} elapsed=5s checked=30 "
                    "req_s=6 p99=<1ms p999=>=102.35ms max=200ms\n"
                    "soak_test.go:2: wave={} idle_goroutines=3 base=3 "
                    "live_heap_bytes=100 gc_total=12\n")
            log.write_text(wave.format(8, 1))
            status.write_text("0")
            with self.assertRaises(ValueError):
                journal.soak_rows(folder)
            status.write_text("1")
            journal.soak_rows(folder)
            with (folder / "rounds.csv").open() as stream:
                row, = csv.DictReader(stream)
                self.assertEqual(row["p999"], ">=102.35ms")
            log.write_text("".join(wave.format(n, i) for i, n in
                                   enumerate([8, 128, 512, 512, 512, 8], 1)))
            status.write_text("0")
            journal.soak_rows(folder)
            with (folder / "rounds.csv").open() as stream:
                self.assertEqual(len(list(csv.DictReader(stream))), 6)

    def test_keep_failed_and_mixed_runs(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            out = root / "history" / "crud.csv"
            folder = root / "jet-crud.example"
            folder.mkdir()
            (folder / "rounds.csv").write_text("round,server\n0,before\n")
            (folder / "mode.txt").write_text("--cross-focus")
            (folder / "exit-status").write_text("1")
            self.assertEqual(journal.host_samples(folder)["sampled_power"], "unknown")
            (folder / "run.log").write_text("Now drawing from 'AC Power'\n")
            self.assertEqual(journal.host_samples(folder)["sampled_power"], "AC Power")
            (folder / "resources.log").write_text(
                "kern.memorystatus_vm_pressure_level: 2\n"
                "Now drawing from 'Battery Power'\n"
                "kern.memorystatus_vm_pressure_level: 1\n")
            for _ in range(2):
                journal.rebuild(root, out)
                with out.open() as f:
                    row, = csv.DictReader(f)
                self.assertEqual(row["exit_status"], "1")
                self.assertEqual(row["sampled_power"], "mixed")
                self.assertEqual(row["peak_pressure"], "2")


if __name__ == "__main__":
    unittest.main()
