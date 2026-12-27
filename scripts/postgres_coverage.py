"""Merge Go set profiles from the current disposable applications only."""

from pathlib import Path
import re
import sys

AUTH = "shanraq.com/auth"
ADMIN = "shanraq.com/resource/admin"
TYPES = "shanraq.com/resource/types"
MINIMUM = {AUTH: 90, ADMIN: 85, TYPES: 100}
SCOPES = {
    "panel": {AUTH, ADMIN},
    "suite": set(MINIMUM),
    "orders": set(MINIMUM),
    "books": {TYPES},
}
POSITION = re.compile(r".+\.go:\d+\.\d+,\d+\.\d+")


def package(block):
    return block.rsplit("/", 1)[0]


def read_profile(path):
    sizes, hits = {}, set()
    with path.open(encoding="utf-8") as stream:
        if stream.readline().strip() != "mode: set":
            raise ValueError(f"{path}: expected set coverage")
        for line in stream:
            block, count, hit = line.split()
            if not POSITION.fullmatch(block) or not count.isdecimal() or hit not in ("0", "1"):
                raise ValueError(f"{path}: invalid coverage row")
            if sizes.setdefault(block, int(count)) != int(count):
                raise ValueError(f"{path}: inconsistent size for {block}")
            if hit == "1":
                hits.add(block)
    return sizes, hits


def combine(directory):
    sizes, hits = read_profile(directory / "library.out")
    if {package(block) for block in sizes} != set(MINIMUM):
        raise ValueError("Incomplete library coverage")
    for name, scope in SCOPES.items():
        measured, executed = read_profile(directory / f"{name}.out")
        expected = {key: n for key, n in sizes.items() if package(key) in scope}
        if measured != expected:
            raise ValueError(f"{name}: coverage blocks differ from the library")
        hits.update(executed)
    return sizes, hits


def check(sizes, hits):
    failed = []
    for pkg, minimum in MINIMUM.items():
        blocks = [key for key in sizes if package(key) == pkg]
        total = sum(sizes[key] for key in blocks)
        count = sum(sizes[key] for key in blocks if key in hits)
        print(f"{pkg:<32} {100 * count / max(total, 1):5.1f}%  {count}/{total}  minimum {minimum}%")
        if not total or count * 100 < minimum * total:
            failed.append(pkg)
    if failed:
        raise ValueError("Below minimum coverage for " + ", ".join(failed))


def main(directory, output):
    sizes, hits = combine(directory)
    output.parent.mkdir(parents=True, exist_ok=True)
    with output.open("w", encoding="utf-8") as stream:
        print("mode: set", file=stream)
        for block, count in sizes.items():
            print(block, count, int(block in hits), file=stream)
    check(sizes, hits)


if __name__ == "__main__":
    try:
        main(Path(sys.argv[1]), Path(sys.argv[2]))
    except (OSError, ValueError) as error:
        sys.exit(str(error))
