import tempfile
import unittest
from itertools import product
from pathlib import Path

import report


class OverloadReportTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name)
        (self.folder / "exit-status").write_text("0")
        self.rows = ["profile,round,policy,phase,offered,ok,refused,within_12ms,"
                     "p99_us,p999_us,health,limit,increases,decreases,send_p99_us"]
        for profile, policy, phase, i in product(report.PROFILES, report.POLICIES, report.OFFERED, range(4)):
            n = report.OFFERED[phase]
            self.rows.append(f"{profile},{i},{policy},{phase},{n},{n-1},1,100,"
                             f"{1000*(i+1)},5000,{n//50},16,0,0,100")

    def render(self, rows):
        (self.folder / "rounds.csv").write_text("\n".join(rows))
        return report.summarize(self.folder)

    def test_counts_and_medians(self):
        self.assertIn("|postgres|burst|fixed|19200|19196|4|400|2.500|5.000|0.100|384|",
                      self.render(self.rows))

    def test_isolated_recovery(self):
        (self.folder / "mode.txt").write_text("isolated-1200")
        self.rows[0] += ",refused_first_250ms,first_100_ms"
        rows = [self.rows[0]] + [row + ",1,101" for row in self.rows[1:]]
        self.assertIn("|postgres|adaptive|4|0|101, 101, 101, 101|", self.render(rows))
        rows[2] = rows[2].replace(",100,1,101", ",43000,1,101")
        self.assertIn("|memory|fixed|43.000|0.100|0.100|", self.render(rows))
        for invalid in (",2,101", ",1,99", ",1,2001"):
            rows[1] = self.rows[1] + invalid
            with self.assertRaises(ValueError):
                self.render(rows)

    def test_refusal_breakdown(self):
        rows = [self.rows[0] + ",refused_at_max"]
        rows += [row + (",1" if ",fixed," in row else ",0") for row in self.rows[1:]]
        text = self.render(rows)
        self.assertIn("|memory|normal|adaptive|0|4|", text)
        self.assertIn("|postgres|normal|fixed|4|0|", text)
        for invalid in (0, 2, -1):
            rows[1] = f"{self.rows[1]},{invalid}"
            with self.assertRaises(ValueError):
                self.render(rows)

    def test_wait_counts(self):
        (self.folder / "mode.txt").write_text("isolated-wait-4-3ms")
        rows = [self.rows[0] + ",refused_first_250ms,first_100_ms,refused_at_max,admitted_after_wait"]
        rows += [row.replace(",fixed,", ",wait,") + ",1,101,1," + ("2" if ",fixed," in row else "0")
                 for row in self.rows[1:]]
        self.assertIn("|postgres|normal|8|", self.render(rows))
        for policy, count in (("wait", 2000), ("adaptive", 1), ("wait", -1)):
            copy = rows.copy()
            i = next(i for i, row in enumerate(copy) if f",{policy}," in row)
            copy[i] = copy[i].rsplit(",", 1)[0] + f",{count}"
            with self.assertRaises(ValueError):
                self.render(copy)

    def test_spikes(self):
        (self.folder / "mode.txt").write_text("isolated-spikes-4-3ms")
        rows = [self.rows[0] + ",refused_at_max,admitted_after_wait"]
        rows += [row.replace(",fixed,", ",wait,").replace(",normal,", ",spikes,") + ",1,0"
                 for row in self.rows[1:] if ",normal," in row]
        text = self.render(rows)
        self.assertIn("|memory|spikes|wait|8000|7996|", text)
        self.assertNotIn("Recovery", text)
        with self.assertRaises(ValueError):
            self.render(rows[:-1])

    def test_sustained(self):
        (self.folder / "mode.txt").write_text("isolated-crud-8")
        rows = ["profile,round,policy,connections,seconds,cycles,ops_s,cycle_p99_us,"
                "cycle_p999_us,increases,decreases"]
        for profile, policy, i in product(report.PROFILES, report.POLICIES, range(2)):
            rows.append(f"{profile},{i},{policy},8,20.0,400,100,200,300,0,0")
        self.assertIn("|memory|fixed|0|400|100.00|0.200|0.300|0|0|", self.render(rows))
        for invalid in (rows[:-1], rows + [rows[1]], [rows[0], rows[1].replace(",100,", ",101,"), *rows[2:]]):
            with self.assertRaises(ValueError):
                self.render(invalid)

    def test_prediction(self):
        (self.folder / "mode.txt").write_text("predict-spikes")
        rows = [self.rows[0] + ",refused_at_max,admitted_after_wait,rejected_by_prediction"]
        for profile, policy, phase, i in product(report.PROFILES, report.PREDICT, ("spikes", "slower"), range(6)):
            rows.append(f"{profile},{i},{policy},{phase},2000,1999,1,1900,1000,2000,40,16,0,0,10,"
                        f"1,0,{int(policy == 'predict')}")
        self.assertIn("|postgres|slower|predict|0|6|", self.render(rows))
        for invalid in (rows[:-1], rows + [rows[1]], [*rows[:-1], rows[-1][:-1] + "2"],
                        [rows[0], rows[1][:-1] + "1", *rows[2:]]):
            with self.assertRaises(ValueError):
                self.render(invalid)

    def test_prediction_load_pool(self):
        (self.folder / "mode.txt").write_text("predict-load")
        rows = [self.rows[0] + ",refused_first_250ms,first_100_ms,refused_at_max,"
                "admitted_after_wait,rejected_by_prediction," + ",".join(report.POOL)]
        for profile, policy, phase, i in product(report.PROFILES, report.PREDICT, report.OFFERED, range(3)):
            n = report.OFFERED[phase]
            pool = f"{n-1},1,{(n-1)*1000},2000" if profile == "postgres" else "0,0,0,0"
            rows.append(f"{profile},{i},{policy},{phase},{n},{n-1},1,100,1000,2000,{n//50},16,"
                        f"0,0,100,1,101,1,0,0,{pool}")
        self.assertIn("|burst|predict|14397|3|1.000|2.000|", self.render(rows))
        for invalid in ([row.rsplit(",", 4)[0] for row in rows],
                        [rows[0], rows[1].rsplit(",", 4)[0] + ",1,0,0,0", *rows[2:]],
                        [*rows[:-1], rows[-1].replace(",2999,1,2999000", ",3000,1,2999000")]):
            with self.assertRaises(ValueError):
                self.render(invalid)

    def test_prediction_crud(self):
        (self.folder / "mode.txt").write_text("predict-crud")
        rows = ["profile,round,policy,connections,seconds,cycles,ops_s,cycle_p99_us,"
                "cycle_p999_us,increases,decreases,sample_cycles,post_p99_us,get_p99_us,"
                "put_p99_us,delete_p99_us," + ",".join(report.POOL)]
        for profile, policy, i in product(report.PROFILES, report.PREDICT, range(3)):
            pool = "2000,2,4000000,6000" if profile == "postgres" else "0,0,0,0"
            rows.append(f"{profile},{i},{policy},8,8.0,400,250,200,300,0,0,26,40,30,20,10,{pool}")
        result = self.render(rows)
        self.assertIn("|predict|2|2000|2|2.000|3.000|", result)
        self.assertIn("|memory|predict|2|26|40|30|20|10|", result)
        for old, new in ((",26,", ",24,"), (",40,", ",0,"), ("2000,2", "1999,2"),
                         ("2000,2", "2000,2001"), ("2000,2", "2000,0")):
            with self.assertRaises(ValueError):
                self.render([*rows[:-1], rows[-1].replace(old, new)])

    def test_incomplete(self):
        for rows in (self.rows[:-1], self.rows + [self.rows[1]]):
            with self.assertRaises(ValueError):
                self.render(rows)
        (self.folder / "exit-status").write_text("2")
        with self.assertRaises(ValueError):
            self.render(self.rows)

    def test_accounting_and_control(self):
        for old, new in (("1999", "1998"), (",16,", ",15,"), (",40,", ",0,")):
            rows = self.rows.copy()
            rows[1] = rows[1].replace(old, new)
            with self.assertRaises(ValueError):
                self.render(rows)


class GridTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name)
        (self.folder / "exit-status").write_text("0")

    def grid(self, batch):
        (self.folder / "mode.txt").write_text("db-batch" if batch else "db-grid")
        methods = "" if batch else ",sample_cycles,post_p99_us,get_p99_us,put_p99_us,delete_p99_us"
        rows = ["profile,round,policy,connections,seconds,cycles,ops_s,cycle_p99_us,"
                "cycle_p999_us,increases,decreases" + methods + "," + ",".join(report.POOL)]
        for (profile, policy), n, i in product(report.BATCH if batch else report.GRID,
                                                report.CLIENTS, range(4)):
            count = 320 if policy in ("set", "named") else 160
            acquired = 0 if profile == "memory" else count * (1 if batch else 5)
            tail = "" if batch else f",{count//16},101,102,103,104"
            rows.append(f"{profile},{i},{policy},{n},{4 if batch else 5},{count},"
                        f"{count//4 if batch else count},1000,2000,0,0{tail},{acquired},0,0,0")
        return rows

    def render(self, rows):
        (self.folder / "rounds.csv").write_text("\n".join(rows))
        return report.summarize(self.folder)

    def test_complete(self):
        for batch, policy in [(False, "named"), (True, "set")]:
            result = self.render(self.grid(batch))
            self.assertIn(f"|128|postgres|{policy}|", result)
            self.assertIn("|+100.00%|4/4|", result)

    def test_schedule(self):
        rows = self.grid(True)
        (self.folder / "mode.txt").write_text("db-schedule")
        samples = [rows[0] + ",admission_ns"]
        for i in range(4):
            for n in report.CLIENTS[i:] + report.CLIENTS[:i]:
                for policy in (("gate8", "direct") if i in (1, 2) else ("direct", "gate8")):
                    samples.append(f"postgres,{i},{policy},{n},4,160,40,1000,2000,0,0,160,0,320000,0,160000")
        self.assertIn("|1.000|2.000|3.000|", self.render(samples))
        for bad in [samples[:-1], samples[:1] + samples[2:3] + samples[1:2] + samples[3:],
                    samples[:-1] + [samples[-1].rsplit(",", 1)[0] + ",-1"]]:
            with self.assertRaises(ValueError):
                self.render(bad)

    def test_incomplete_or_inconsistent(self):
        for batch in (False, True):
            rows = self.grid(batch)
            for broken in (rows[:-1], rows + rows[-1:],
                           rows[:-1] + [rows[-1].replace(",1000,2000,", ",2001,2000,")],
                           rows[:-1] + [rows[-1].rsplit(",", 4)[0] + ",1,0,0,0"]):
                with self.assertRaises(ValueError):
                    self.render(broken)


if __name__ == "__main__":
    unittest.main()
