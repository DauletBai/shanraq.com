"""Count TCP attempts in a disposable readhttp test build, never for timing."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]


def replace_once(source, before, after):
    if source.count(before) != 1:
        raise ValueError(f"unsupported Go source layout at {before!r}")
    return source.replace(before, after)


def instrument(source):
    # Each direction has a single owner under fd's existing read/write lock.
    # TestKernelIO takes its snapshot after the server worker has terminated.
    source = replace_once(source, "type FD struct {", """type FD struct {
    ShanraqReads, ShanraqData, ShanraqAgain, ShanraqWait uint64
    ShanraqWrites, ShanraqBlocked uint64""")
    read = "n, err := ignoringEINTRIO(syscall.Read, fd.Sysfd, p)"
    source = replace_once(source, read, read + """
        fd.ShanraqReads++
        if n > 0 { fd.ShanraqData++ }
        if err == syscall.EAGAIN { fd.ShanraqAgain++ }""")
    start = source.index("func (fd *FD) Read(p []byte)")
    end = source.index("\n}", start)
    wait = "if err = fd.pd.waitRead(fd.isFile); err == nil {"
    body = replace_once(source[start:end], wait, "fd.ShanraqWait++\n"+wait)
    source = source[:start] + body + source[end:]
    write = "n, err := ignoringEINTRIO(syscall.Write, fd.Sysfd, p[nn:max])"
    return replace_once(source, write, write + """
        fd.ShanraqWrites++
        if err == syscall.EAGAIN { fd.ShanraqBlocked++ }""")


def run(tmp, output):
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], cwd=ROOT, text=True).strip())
    fd = goroot / "src/internal/poll/fd_unix.go"
    tcp = goroot / "src/net/tcpsock.go"
    test = ROOT / "readhttp/kernel_probe_test.go"
    if test.exists():
        raise FileExistsError(test)
    (tmp / fd.name).write_text(instrument(fd.read_text()))
    (tmp / tcp.name).write_text(tcp.read_text() + """
func (c *TCPConn) ShanraqProbe() (uint64, uint64, uint64, uint64, uint64, uint64) {
    f := &c.fd.pfd
    return f.ShanraqReads, f.ShanraqData, f.ShanraqAgain, f.ShanraqWait, f.ShanraqWrites, f.ShanraqBlocked
}
""")
    mapping = {str(p): str(tmp / p.name) for p in (fd, tcp)}
    mapping[str(test)] = str(ROOT / "scripts/perf/kernel_io.go.tmpl")
    overlay = tmp / "probe.json"
    overlay.write_text(json.dumps({"Replace": mapping}))
    # Toolchains installed under the module cache need a separate module
    # cache for overlays. This project has no third-party dependencies.
    env = dict(os.environ, GOROOT=str(goroot), GOMODCACHE=str(tmp / "modules"),
               GOTOOLCHAIN="local", GOPROXY="off", GOWORK="off", CGO_ENABLED="0")
    args = [goroot / "bin/go", "test", "-p", "2", "-overlay", overlay]
    if output:
        if output.exists():
            raise FileExistsError(output)
        args.extend(["-c", "-o", output.resolve()])
    else:
        args.extend(["-v", "-count=1", "-run", "^TestKernelIO$"])
    subprocess.run([*args, "./readhttp"], cwd=ROOT, env=env, check=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compile", type=Path, help="build a probe binary for GOOS/GOARCH")
    options = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="shanraq-probe-") as directory:
        run(Path(directory), options.compile)
