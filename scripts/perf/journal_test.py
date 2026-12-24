import csv
import tempfile
import unittest
from pathlib import Path

import journal


class JournalTest(unittest.TestCase):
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
