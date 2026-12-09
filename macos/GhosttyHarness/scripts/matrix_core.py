"""Shared constants and helpers for run_matrix.py: the private tmux server, the
GhosttyHarness.app viewer, and the probe event log."""

from __future__ import annotations

import json
import os
import re
import signal
import subprocess
import time
from pathlib import Path

HARNESS_DIR = Path(__file__).resolve().parent.parent
MACOS_DIR = HARNESS_DIR.parent
CACHE = Path(os.environ.get("AMX_MACOS_CACHE", MACOS_DIR / ".cache")) / "ghostty-harness"
APP = CACHE / "build/Debug/GhosttyHarness.app/Contents/MacOS/GhosttyHarness"
PROBE = HARNESS_DIR / "scripts/probe.py"
TMUX_CONF = HARNESS_DIR / "tmux.conf"

# Variables that would tie a test agent to the session running this driver:
# the outer agent's identity and terminal attachment.
DROPPED_ENV = re.compile(
    r"^(CLAUDECODE|CLAUDE_CODE_.*|CLAUDE_PID|CLAUDE_EFFORT|CODEX_CI|CODEX_SESSION_ID|CODEX_THREAD_ID"
    r"|ASL_.*|TMUX|TMUX_PANE|TERM|TERMINFO|TERM_PROGRAM.*|COLORTERM|AMX_.*)$"
)

AGENTS = {
    "claude": ["claude"],
    "codex": ["codex"],
    "copilot": ["copilot"],
}
# Asked so the answer never appears in the question.
QUESTION = "Reply with only the uppercase concatenation of the words amx, harness and ok. No other text."
ANSWER = "AMXHARNESSOK"
FOLLOW_UP = "Now reply with only the lowercase concatenation of the words amx, reattached and ok."
FOLLOW_UP_ANSWER = "amxreattachedok"


class Failure(Exception):
    pass


def clean_env() -> dict[str, str]:
    return {k: v for k, v in os.environ.items() if not DROPPED_ENV.match(k)}


def wait_for(predicate, timeout: float, what: str, interval: float = 0.25):
    deadline = time.monotonic() + timeout
    while True:
        value = predicate()
        if value:
            return value
        if time.monotonic() > deadline:
            raise Failure(f"timed out after {timeout:.0f}s waiting for {what}")
        time.sleep(interval)


class Tmux:
    def __init__(self, binary: str, run_dir: Path, env: dict[str, str]):
        self.binary = binary
        # A short socket path: sun_path is 104 bytes on macOS.
        self.socket = Path(f"/tmp/amx-gh-{os.getpid()}.sock")
        self.run_dir = run_dir
        self.env = env

    @property
    def base(self) -> list[str]:
        return [self.binary, "-S", str(self.socket), "-f", str(TMUX_CONF)]

    def run(self, *args: str, check: bool = True) -> str:
        proc = subprocess.run(self.base + list(args), capture_output=True, text=True, env=self.env)
        if check and proc.returncode != 0:
            raise Failure(f"tmux {' '.join(args)} failed: {proc.stderr.strip()}")
        return proc.stdout

    def version(self) -> str:
        return subprocess.run([self.binary, "-V"], capture_output=True, text=True).stdout.strip()

    def new_session(self, name: str, argv: list[str], cwd: Path) -> None:
        self.run("new-session", "-d", "-s", name, "-x", "120", "-y", "36", "-c", str(cwd), "--", *argv)

    def fmt(self, target: str, fmt: str) -> str:
        return self.run("display-message", "-p", "-t", target, fmt).strip()

    def capture(self, target: str, path: Path | None = None) -> str:
        text = self.run("capture-pane", "-p", "-t", target)
        if path:
            path.write_text(text)
        return text

    def has_session(self, name: str) -> bool:
        return subprocess.run(self.base + ["has-session", "-t", name], capture_output=True, env=self.env).returncode == 0

    def attached(self, name: str) -> int:
        return int(self.fmt(name, "#{session_attached}") or 0)

    def kill_server(self) -> None:
        subprocess.run(self.base + ["kill-server"], capture_output=True, env=self.env)
        self.socket.unlink(missing_ok=True)


class Harness:
    """One GhosttyHarness.app process attached to one tmux session."""

    count = 0

    def __init__(self, run_dir: Path, tmux: Tmux, session: str):
        Harness.count += 1
        self.name = f"viewer-{Harness.count:02d}-{session}"
        self.log = run_dir / f"{self.name}.log"
        self.control = run_dir / f"{self.name}.ctl"
        os.mkfifo(self.control)
        attach = " ".join(f"'{a}'" for a in tmux.base + ["attach-session", "-t", session])
        env = dict(tmux.env)
        env.update(
            AMX_HARNESS_COMMAND=f"exec {attach}",
            AMX_HARNESS_CONTROL=str(self.control),
            AMX_HARNESS_LOG=str(self.log),
        )
        self.stdout = open(run_dir / f"{self.name}.stdout", "w")
        self.proc = subprocess.Popen([str(APP)], env=env, stdout=self.stdout, stderr=subprocess.STDOUT)
        # O_RDWR never blocks on a FIFO, unlike O_WRONLY before the reader opens.
        self.fd = os.open(self.control, os.O_RDWR)
        self.seq = 0
        wait_for(lambda: self.log.exists() and "- ready" in self.log.read_text(), 30, f"{self.name} ready")

    @property
    def pid(self) -> int:
        return self.proc.pid

    def cmd(self, verb: str, args: str = "", timeout: float = 15) -> str:
        self.seq += 1
        line_id = f"c{self.seq}"
        os.write(self.fd, f"{line_id} {verb} {args}".rstrip().encode() + b"\n")

        def result():
            for line in self.log.read_text().splitlines():
                if line.startswith(line_id + " "):
                    return line
            return None

        line = wait_for(result, timeout, f"{self.name} {verb}")
        status, _, detail = line[len(line_id) + 1:].partition(" ")
        if status != "ok":
            raise Failure(f"{self.name} {verb} {args}: {detail}")
        return detail

    def size(self) -> tuple[int, int]:
        detail = self.cmd("size")
        fields = dict(f.split("=") for f in detail.split())
        return int(fields["cols"]), int(fields["rows"])

    def screen(self, path: Path) -> str:
        self.cmd("screen", str(path))
        return path.read_text()

    def kill(self) -> None:
        os.kill(self.proc.pid, signal.SIGKILL)
        self.proc.wait(10)
        self.close()

    def quit(self) -> None:
        if self.proc.poll() is None:
            try:
                self.cmd("quit", timeout=5)
            except Failure:
                pass
            try:
                self.proc.wait(10)
            except subprocess.TimeoutExpired:
                self.proc.kill()
        self.close()

    def close(self) -> None:
        if self.fd >= 0:
            os.close(self.fd)
            self.fd = -1
        self.stdout.close()


def rows(text: str) -> list[str]:
    lines = [line.rstrip() for line in text.split("\n")]
    while lines and not lines[-1]:
        lines.pop()
    return lines


def probe_events(path: Path) -> list[dict]:
    if not path.exists():
        return []
    return [json.loads(line) for line in path.read_text().splitlines() if line.strip()]


def probe_input_since(path: Path, start: int) -> bytes:
    return b"".join(bytes.fromhex(e["hex"]) for e in probe_events(path)[start:] if e["event"] == "input")


def process_start(pid: int) -> str:
    return subprocess.run(["ps", "-o", "lstart=", "-p", str(pid)], capture_output=True, text=True).stdout.strip()


def process_command(pid: int) -> str:
    return subprocess.run(["ps", "-o", "command=", "-p", str(pid)], capture_output=True, text=True).stdout.strip()
