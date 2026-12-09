"""Live agent cases for run_matrix.py: Claude, Codex, and Copilot each in their
own tmux session, with a viewer killed and reattached mid-run."""

from __future__ import annotations

import re
import time
from pathlib import Path

from matrix_core import (
    ANSWER,
    FOLLOW_UP,
    FOLLOW_UP_ANSWER,
    QUESTION,
    Failure,
    Harness,
    Tmux,
    process_command,
    process_start,
    wait_for,
)

TRUST = re.compile(r"trust|Do you want to work in this folder|allow .* to work", re.I)
UPDATE = re.compile(r"update available|new version", re.I)


def settle(tmux: Tmux, session: str, timeout: float, log: list[str]) -> str:
    """Wait for the agent's screen to stop changing, answering folder-trust
    prompts with Enter (their first, accepting choice) on the way."""
    deadline = time.monotonic() + timeout
    last, stable_since = "", time.monotonic()
    while time.monotonic() < deadline:
        screen = tmux.capture(session)
        if screen != last:
            last, stable_since = screen, time.monotonic()
        elif time.monotonic() - stable_since > 3 and screen.strip():
            if UPDATE.search(screen) and not TRUST.search(screen):
                raise Failure(f"{session} shows an update prompt; not answering it automatically")
            if TRUST.search(screen):
                log.append("answered a folder-trust prompt with enter")
                tmux.run("send-keys", "-t", session, "Enter")
                last = ""
                time.sleep(2)
                continue
            return screen
        time.sleep(0.5)
    raise Failure(f"{session} screen never settled")


def ask(viewer: Harness, tmux: Tmux, session: str, question: str, answer: str, timeout: float) -> str:
    viewer.cmd("type", question)
    time.sleep(1)
    viewer.cmd("key", "enter")

    def answered():
        screen = tmux.capture(session)
        return screen if re.search(rf"(?<![A-Za-z]){answer}(?![A-Za-z])", screen) else None

    return wait_for(answered, timeout, f"{session} answer {answer}", interval=1)


def run_agent(name: str, argv: list[str], run_dir: Path, tmux: Tmux) -> dict:
    work = run_dir / f"work-{name}"
    work.mkdir()
    notes: list[str] = []
    tmux.new_session(name, argv, work)
    pane_pid = int(tmux.fmt(name, "#{pane_pid}"))
    started = process_start(pane_pid)
    record: dict = {"argv": argv, "pane_pid": pane_pid, "process_command": process_command(pane_pid), "notes": notes}
    viewer = Harness(run_dir, tmux, name)
    try:
        wait_for(lambda: tmux.attached(name) == 1, 15, f"{name} attach")
        record["viewer_1_pid"] = viewer.pid
        settle(tmux, name, 120, notes)
        viewer.screen(run_dir / f"{name}-1-start-ghostty.txt")
        tmux.capture(name, run_dir / f"{name}-1-start-tmux.txt")
        ask(viewer, tmux, name, QUESTION, ANSWER, 240)
        time.sleep(2)
        tmux.capture(name, run_dir / f"{name}-2-answer-tmux.txt")
        seen = viewer.screen(run_dir / f"{name}-2-answer-ghostty.txt")
        record["answer_in_ghostty"] = ANSWER in seen

        # Viewer crash: SIGKILL, never a clean detach.
        viewer.kill()
        wait_for(lambda: tmux.attached(name) == 0, 15, f"{name} client gone after SIGKILL")
        record["after_kill"] = {
            "session_alive": tmux.has_session(name),
            "pane_pid": int(tmux.fmt(name, "#{pane_pid}")),
            "process_start": process_start(pane_pid),
            "attached_clients": tmux.attached(name),
        }

        viewer = Harness(run_dir, tmux, name)
        wait_for(lambda: tmux.attached(name) == 1, 15, f"{name} reattach")
        record["viewer_2_pid"] = viewer.pid
        time.sleep(2)
        seen = viewer.screen(run_dir / f"{name}-3-reattach-ghostty.txt")
        record["answer_visible_after_reattach"] = ANSWER in seen
        ask(viewer, tmux, name, FOLLOW_UP, FOLLOW_UP_ANSWER, 240)
        time.sleep(2)
        tmux.capture(name, run_dir / f"{name}-4-followup-tmux.txt")
        seen = viewer.screen(run_dir / f"{name}-4-followup-ghostty.txt")
        record["follow_up_in_ghostty"] = FOLLOW_UP_ANSWER in seen
        record["after_reattach"] = {
            "pane_pid": int(tmux.fmt(name, "#{pane_pid}")),
            "process_start": process_start(pane_pid),
        }
        same = (
            record["after_kill"]["session_alive"]
            and record["after_kill"]["pane_pid"] == pane_pid
            and record["after_reattach"]["pane_pid"] == pane_pid
            and record["after_kill"]["process_start"] == started
            and record["after_reattach"]["process_start"] == started
        )
        record["same_process"] = same
        record["status"] = (
            "passed"
            if same and record["answer_in_ghostty"] and record["answer_visible_after_reattach"]
            and record["follow_up_in_ghostty"] and viewer.pid != record["viewer_1_pid"]
            else "failed"
        )
    except Failure as err:
        record["status"] = "failed"
        record["error"] = str(err)
        try:
            tmux.capture(name, run_dir / f"{name}-failure-tmux.txt")
        except Failure:
            pass
    finally:
        viewer.quit()
        # Ending the agent is an explicit act, separate from closing the viewer.
        tmux.run("kill-session", "-t", name, check=False)
    record["process_start"] = started
    return record
