"""Drive the actual binary on a disposable terminal, leaving stdout piped."""
import fcntl
import json
from pathlib import Path
import os
import pty
import re
import select
import signal
import struct
import subprocess
import sys
import termios
import time


def expect(text):
    data = b""
    deadline = time.monotonic() + 5
    while text not in data:
        left = deadline - time.monotonic()
        if left <= 0 or not select.select([master], [], [], left)[0]:
            raise RuntimeError(f"missing {text!r} in {data[-300:]!r}")
        data += os.read(master, 8192)
    return data


binary, mode = sys.argv[1:]
master, slave = pty.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 100, 0, 0))
before = termios.tcgetattr(slave)
os.environ["TERM"] = "xterm-256color"
if mode in ("cancel", "confirm-skip", "local"):
    os.environ["NO_COLOR"] = "1"
args = ["i", "web", "uat", "-pt"] if mode == "target" else ["b", "-p"]
if mode == "ops":
    args = ["ops", "pick"]
if mode.startswith("confirm-"):
    args = ["b", "demo" if mode == "confirm-tamper" else "demo,platform", "-a"]
if mode == "local":
    args = ["b", "demo", "-p", "-t"]
if mode == "apply-target":
    args = ["b", "demo", "-at"]
with subprocess.Popen([binary, *args], stdin=slave, stderr=slave,
                      stdout=subprocess.PIPE) as child:
    try:
        if mode in ("target", "local"):
            flags_menu = expect(b"Esc Cancel")
            if b"--save-plan" in flags_menu or b"-refresh-only -detailed-exitcode" not in flags_menu:
                raise RuntimeError("unexpected plan presets with plan JSON enabled")
            os.write(master, b"none\r")
            frame = expect(b"Tab Choose one")
            if mode == "local":
                assert "Plan · Select target".encode() in frame and b"Enter All instances" in frame
                if b"terraform_data.sample" not in frame:
                    raise RuntimeError("local resource missing")
                os.write(master, b"sample\r")
            else:
                os.write(master, b"sample\t")
        if mode == "apply-target":
            expect(b"apply flags")
            os.write(master, b"none\r")
            expect(b"Tab Choose one")
            os.write(master, b"\x03")
        elif mode == "ops":
            expect(b"probe")
            os.write(master, b"probe\r")
            expect(b"arguments")
            os.write(master, b'"two words"\r')
            expect(b"Quit")
            os.write(master, b"\r")
        elif mode == "target":
            frame = expect(b"terraform_data.sample[3]")
            if not (frame.index(b"Loading plan targets") < frame.index(b"terraform init")
                    < frame.index(b"terraform state list") < frame.index(b"terraform_data.sample[3]")):
                raise RuntimeError("target loading feedback out of order")
            if b"INIT_NOISE" in frame:
                raise RuntimeError("initialization output entered the target menu")
            ticks = "Loading… ".encode()
            if frame.count(ticks) < 2 or not (
                frame.rindex(ticks) < frame.rindex(b"\r\x1b[K")
                < frame.index(b"fixture-diagnostic") < frame.index(b"terraform_data.sample[3]")
            ):
                raise RuntimeError("spinner missing or overwrote diagnostics")
            os.write(master, b"\x03")
        elif mode.startswith("confirm-"):
            expect("apply flags · 2 workspaces · demo  platform".encode() if mode == "confirm-skip" else b"apply flags")
            os.write(master, b"custom\r")
            frame = expect(b"Enter Submit")
            if mode == "confirm-skip":
                assert b"-refresh=false -parallelism=4" in frame
            os.write(master, b"-parallelism=4\r")
            expect(b"[y/N]" if mode == "confirm-tamper" else b"s skip")
            if mode == "confirm-tamper":
                plan, = Path("tf/tmp/plans").glob("base.demo.apply.*.tfplan")
                plan.write_text("changed after review")
                os.write(master, b"yes\r")
                expect(b"saved plan changed during review")
            elif mode == "confirm-interrupt":
                child.send_signal(signal.SIGINT)
            elif mode == "confirm-skip":
                second_start = time.monotonic()
                os.write(master, b"s\r")
                expect(b"s skip")
                time.sleep(0.25)
                approval = time.monotonic()
                os.write(master, b"yes\r")
            else:
                os.write(master, b"n\r")
        elif mode == "cancel":
            frame = expect(b"Esc Cancel")
            assert b"Type to filter" in frame and "↑↓ Move".encode() in frame
            os.write(master, b"\tzzz")
            assert b"0/2" in expect(b"No matches")
            os.write(master, b"\x03")
        elif mode != "local":
            expect(b"platform")
            os.write(master, b"dmo\r")
            transition = expect(b"plan flags")
            # Return to the menu origin and erase below it before drawing flags.
            if not re.search(rb"\x1b\[\d*A.*\x1b\[(?:0)?J", transition.split(b"plan flags")[0], re.S):
                raise RuntimeError(f"menu transition: {transition!r}")
            if mode.startswith("custom"):
                os.write(master, b"custom\r")
                expect(b"Enter Submit")
                os.write(master, b"test\r")
                expect(b"ERROR  Flags must start")
                os.write(master, b"\x15-refresh=false -parallelism=4\r" if mode == "custom" else b"\x1b")
            else:
                os.write(master, b"\x1b" if mode == "escape" else b"none\r")
        output, _ = child.communicate(timeout=5)
        if mode.startswith("confirm-"):
            events = [json.loads(line) for path in sorted(Path("tf/tmp/runs").glob("*.jsonl"))
                      for line in path.read_text().splitlines()]
            last = events[-1]
            assert last["source"] == "menu" and last["changes"]["create"] == ["terraform_data.sample"]
            ms = last["durationMs"]
            assert all(phase in ms for phase in ("init", "plan", "show"))
            if mode == "confirm-skip":
                skipped = events[-2]
                assert skipped["outcome"] == "SKIPPED" and "apply" not in skipped["durationMs"]
                assert last["runId"] == skipped["runId"] and last["planId"] != skipped["planId"]
                assert last["outcome"] == "APPLIED" and last["exitCode"] == 0
                assert "execution" not in skipped
                assert last["execution"] == [{"address":"terraform_data.sample","action":"create","status":"SUCCESS"}]
                assert ms["apply"] <= (time.monotonic() - approval) * 1000
                assert ms["terraform"] <= ms["total"] <= (time.monotonic() - second_start) * 1000 - 240
            elif mode == "confirm-tamper":
                assert last["outcome"] == "FAILED" and "apply" not in ms
            else:
                assert "execution" not in last and last["outcome"] == "CANCELLED" and last["exitCode"] == 130 and "apply" not in ms
        flags = termios.ICANON | termios.ECHO | termios.ISIG
        if (termios.tcgetattr(slave)[3] ^ before[3]) & flags:
            raise RuntimeError("terminal echo, line editing or signals were not restored")
        if mode in ("confirm-interrupt", "confirm-cancel") and child.returncode != 130:
            raise RuntimeError(f"expected 130, got {child.returncode}")
        if (child.returncode == 0) != (mode in ("select","local","ops","custom","confirm-skip")):
            raise RuntimeError(f"unexpected exit {child.returncode}")
        sys.stdout.buffer.write(output)
    finally:
        if child.poll() is None:
            child.kill()
