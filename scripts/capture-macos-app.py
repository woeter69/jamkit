#!/usr/bin/env python3
"""Capture the real application through LaunchServices, with bounded cleanup."""

import argparse
import os
from pathlib import Path
import re
import signal
import subprocess
import sys


def running_pids(executable):
    pattern = "^" + re.escape(str(executable)) + "( |$)"
    result = subprocess.run(
        ["/usr/bin/pgrep", "-u", str(os.getuid()), "-f", pattern], capture_output=True, text=True,
        check=False, timeout=5,
    )
    if result.returncode not in (0, 1):
        raise RuntimeError("Cannot inspect the launched application: " + result.stderr)
    return {int(value) for value in result.stdout.split() if value.isdecimal() and int(value) > 1}


def sample_and_stop(executable, output, log, ignored_pids=frozenset()):
    for pid in running_pids(executable).difference(ignored_pids):
        try:
            subprocess.run(
                ["/usr/bin/sample", str(pid), "1", "1", "-file", str(output.with_suffix(f".sample-{pid}.txt"))],
                stdout=log, stderr=subprocess.STDOUT, timeout=20, check=False,
            )
        except subprocess.TimeoutExpired:
            if log is not None:
                log.write(f"Sampling process {pid} timed out\n")
        finally:
            # Recheck identity after sampling; never kill a reused or unrelated PID.
            if pid in running_pids(executable):
                os.kill(pid, signal.SIGKILL)


def capture(bundle, output, flags=(), timeout=30):
    executable = bundle / "Contents/MacOS/Jamkit"
    output.unlink(missing_ok=True)
    existing = running_pids(executable)
    command = [
        "/usr/bin/open", "-n", "-W", str(bundle),
        "--stdout", str(output.with_suffix(".stdout.txt")),
        "--stderr", str(output.with_suffix(".txt")),
        "--args", "--ui-testing", "--render", str(output), *flags,
    ]
    with output.with_suffix(".launcher.txt").open("w") as log:
        with subprocess.Popen(command, stdout=log, stderr=subprocess.STDOUT) as launcher:
            try:
                status = launcher.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                try:
                    sample_and_stop(executable, output, log, existing)
                finally:
                    if launcher.poll() is None:
                        launcher.kill()
                    launcher.wait(timeout=5)
                raise
            if status:
                raise subprocess.CalledProcessError(status, command)
    if not output.is_file():
        raise RuntimeError("Application exited without a capture: " + str(output))
    with output.open("rb") as data:
        if data.read(8) != b"\x89PNG\r\n\x1a\n":
            raise RuntimeError("Application did not write a PNG: " + str(output))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundle", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    if sys.platform != "darwin":
        parser.error("Native application capture requires macOS")
    bundle = args.bundle.resolve()
    if not (bundle / "Contents/MacOS/Jamkit").is_file():
        parser.error("Jamkit application executable is missing")
    args.output.mkdir(parents=True, exist_ok=True)
    for name, flags in [("light", ()), ("dark", ("--dark",)), ("large", ("--dark", "--large-text"))]:
        capture(bundle, args.output / ("jamkit-macos-" + name + ".png"), flags)


if __name__ == "__main__":
    main()
