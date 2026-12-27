import io
from contextlib import redirect_stdout
from pathlib import Path
import tempfile
import unittest

import postgres_coverage as coverage


class CoverageTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        scopes = dict(coverage.SCOPES, library=set(coverage.MINIMUM))
        for name, scope in scopes.items():
            rows = ["mode: set"]
            for pkg in sorted(scope):
                row = f"{pkg}/sample.go:1.1,2.2 3 "
                rows.append(row + str(int(name in ("orders", "panel"))))
                rows.append(row + "0")
            (self.root / f"{name}.out").write_text("\n".join(rows) + "\n")

    def test_union_and_no_stale_input(self):
        (self.root / "stale.out").write_text("mode: atomic\n")
        output = self.root / "merged.out"
        with redirect_stdout(io.StringIO()):
            coverage.main(self.root, output)
        sizes, hits = coverage.read_profile(output)
        self.assertEqual(len(sizes), 3)
        self.assertEqual(set(sizes), hits)
        self.assertEqual(sum(sizes.values()), 9)

    def test_missing_source(self):
        (self.root / "suite.out").unlink()
        with self.assertRaises(FileNotFoundError):
            coverage.combine(self.root)

    def test_bad_or_incompatible_profile(self):
        path = self.root / "books.out"
        data = path.read_text()
        for bad in ("mode: set\n", data.replace("set", "atomic"),
                    data.replace(" 3 ", " 4 "), data.replace(" 3 ", " 4 ", 1),
                    data.replace("1.1,", "1.2,"), data.replace(" 0\n", " 2\n")):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                path.write_text(bad)
                coverage.combine(self.root)

    def test_rounding_cannot_pass_a_floor(self):
        sizes, hits = coverage.combine(self.root)
        for key in sizes:
            sizes[key] = 8999
        sizes[coverage.AUTH + "/sample.go:3.1,4.1"] = 1001
        with redirect_stdout(io.StringIO()), self.assertRaises(ValueError):
            coverage.check(sizes, hits)


if __name__ == "__main__":
    unittest.main()
