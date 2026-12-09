"""Drive the Session 2 terminal compatibility matrix end to end.

One GhosttyHarness.app viewer at a time attaches, through `tmux attach`, to a
session on a private tmux server (its own socket and config under the run
directory). The deterministic cases run against scripts/probe.py; the live
cases run Claude, Codex, and Copilot, each in its own tmux session, ask each a
question, kill the viewer with SIGKILL, and reattach a new viewer to the same
agent process. Every observation is written to <run>/results.json, with the
captures and logs it names beside it. Nothing outside the run directory is
written.

    python3 -I scripts/run_matrix.py --tmux PATH [--agents claude,codex,copilot] [--skip-probe]
"""

from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import shutil
import subprocess
import sys
from pathlib import Path

# `python3 -I` leaves the script's directory off sys.path. Bytecode stays off
# so source_digest() never hashes a __pycache__.
sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))

from matrix_agents import run_agent  # noqa: E402
from matrix_core import AGENTS, APP, CACHE, HARNESS_DIR, Tmux, clean_env  # noqa: E402
from matrix_probe import run_probe_cases  # noqa: E402


def source_digest() -> str:
    h = hashlib.sha256()
    files = sorted(p for p in HARNESS_DIR.rglob("*") if p.is_file() and ".xcodeproj" not in str(p))
    for p in files:
        h.update(str(p.relative_to(HARNESS_DIR)).encode())
        h.update(p.read_bytes())
    return h.hexdigest()[:16]


def agent_versions() -> dict[str, str]:
    out = {}
    for name, argv in AGENTS.items():
        proc = subprocess.run(argv + ["--version"], capture_output=True, text=True, env=clean_env())
        out[name] = (proc.stdout or proc.stderr).strip().splitlines()[0] if (proc.stdout or proc.stderr) else "unknown"
    return out


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--tmux", default=shutil.which("tmux"))
    parser.add_argument("--agents", default="claude,codex,copilot")
    parser.add_argument("--skip-probe", action="store_true")
    args = parser.parse_args()
    if not args.tmux:
        print("no tmux: pass --tmux", file=sys.stderr)
        return 2
    if not APP.exists():
        print(f"{APP} missing: run scripts/build.sh", file=sys.stderr)
        return 2

    stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    run_dir = CACHE / "runs" / stamp
    run_dir.mkdir(parents=True)
    tmux = Tmux(args.tmux, run_dir, clean_env())
    vendor_stamp = (CACHE / "Vendor/.stamp").read_text().strip()
    results: dict = {
        "run": stamp,
        "run_dir": str(run_dir),
        "harness_source_sha256_16": source_digest(),
        "ghosttykit": vendor_stamp,
        "tmux": tmux.version(),
        "tmux_binary": args.tmux,
        "agents": agent_versions(),
        "macos": subprocess.run(["sw_vers", "-productVersion"], capture_output=True, text=True).stdout.strip(),
        "cases": {},
    }
    # The server starts with the first session; its environment is the
    # sanitized one, so agents inherit nothing of the driver's session.
    try:
        if not args.skip_probe:
            run_probe_cases(run_dir, tmux, results["cases"])
        for name in [a for a in args.agents.split(",") if a]:
            results["cases"][f"{name}-live"] = run_agent(name, AGENTS[name], run_dir, tmux)
    finally:
        tmux.kill_server()
        (run_dir / "results.json").write_text(json.dumps(results, indent=2, ensure_ascii=False) + "\n")
    print(json.dumps({k: v.get("status") for k, v in results["cases"].items()}, indent=2))
    print(run_dir / "results.json")
    return 0 if all(v.get("status") == "passed" for v in results["cases"].values()) else 1


if __name__ == "__main__":
    sys.exit(main())
