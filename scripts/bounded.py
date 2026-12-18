#!/usr/bin/env python3
"""Run verification in its own, bounded POSIX process group."""
import os
import signal
import subprocess
import sys


def group_signal(group, sig):
    try:
        os.killpg(group, sig)
        return True
    except ProcessLookupError:
        return False


def main():
    seconds = float(sys.argv[1])
    process = subprocess.Popen(sys.argv[2:], start_new_session=True)
    code = 1
    try:
        code = process.wait(timeout=seconds)
    except subprocess.TimeoutExpired:
        print(f"Verification exceeded {seconds:g}s", file=sys.stderr)
        code = 124
    except KeyboardInterrupt:
        code = 130
    finally:
        if group_signal(process.pid, signal.SIGTERM):
            try:
                process.wait(timeout=2)
            except subprocess.TimeoutExpired:
                pass
            group_signal(process.pid, signal.SIGKILL)
            process.wait(timeout=2)
            if code == 0:
                print("Verification left a process group running", file=sys.stderr)
                code = 1
    return code


if __name__ == "__main__":
    sys.exit(main())
