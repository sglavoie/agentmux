"""Deterministic terminal cases for run_matrix.py, run against scripts/probe.py."""

from __future__ import annotations

import re
import time
from pathlib import Path

from matrix_core import (
    PROBE,
    Failure,
    Harness,
    Tmux,
    probe_events,
    probe_input_since,
    rows,
    wait_for,
)


def run_probe_cases(run_dir: Path, tmux: Tmux, results: dict) -> None:
    events = run_dir / "probe-events.jsonl"
    tmux.new_session("probe", ["python3", "-I", str(PROBE), str(events)], run_dir)
    wait_for(lambda: any(e["event"] == "start" for e in probe_events(events)), 15, "probe start")
    viewer = Harness(run_dir, tmux, "probe")
    try:
        wait_for(lambda: tmux.attached("probe") == 1, 15, "probe attach")
        time.sleep(1)
        results["capture"] = case_capture(run_dir, tmux, viewer)
        results["resize"] = case_resize(run_dir, tmux, viewer, events)
        results["modified-keys"] = case_modified_keys(tmux, viewer, events)
        results["paste"] = case_paste(viewer, events)
        results["scrolling"] = case_scrolling(run_dir, tmux, viewer)
        # Ctrl+] ends the probe; its session ends, so tmux detaches the viewer
        # and the viewer exits on its own.
        viewer.cmd("key", "ctrl+]")
        wait_for(lambda: viewer.proc.poll() is not None, 15, "viewer exit after session end")
        viewer.close()
    finally:
        if viewer.proc.poll() is None:
            viewer.quit()


def case_capture(run_dir: Path, tmux: Tmux, viewer: Harness) -> dict:
    pane = tmux.capture("probe", run_dir / "capture-tmux.txt")
    seen = viewer.screen(run_dir / "capture-ghostty.txt")
    marker = "PROBE-READY capture marker ✓ éè 中文"
    pane_rows, seen_rows = rows(pane), rows(seen)
    passed = marker in pane and marker in seen and pane_rows == seen_rows
    return {
        "status": "passed" if passed else "failed",
        "marker_in_tmux": marker in pane,
        "marker_in_ghostty": marker in seen,
        "rows_compared": len(pane_rows),
        "rows_equal": pane_rows == seen_rows,
        "artifacts": ["capture-tmux.txt", "capture-ghostty.txt"],
    }


def case_resize(run_dir: Path, tmux: Tmux, viewer: Harness, events: Path) -> dict:
    observations = []
    passed = True
    for width, height in [(1000, 640), (700, 450), (1200, 800)]:
        start = len(probe_events(events))
        detail = viewer.cmd("resize", f"{width} {height}")
        cols, rows_ = viewer.size()

        def tmux_matches():
            return tmux.fmt("probe", "#{window_width}x#{window_height}") == f"{cols}x{rows_}"

        def winch():
            return [e for e in probe_events(events)[start:] if e["event"] == "winch"]

        ok = True
        try:
            wait_for(tmux_matches, 10, "tmux window size")
        except Failure:
            ok = False
        tmux_size = tmux.fmt("probe", "#{window_width}x#{window_height}")
        last = None
        try:
            last = wait_for(winch, 10, "probe SIGWINCH")[-1]
        except Failure:
            # A resize to the size already in effect raises no SIGWINCH.
            last = None
        probe_size = f"{last['cols']}x{last['rows']}" if last else None
        if probe_size is not None and probe_size != f"{cols}x{rows_}":
            ok = False
        time.sleep(0.5)
        same_screen = rows(tmux.capture("probe")) == rows(viewer.screen(run_dir / "resize-ghostty.txt"))
        ok = ok and same_screen
        passed = passed and ok
        observations.append({
            "window_points": f"{width}x{height}",
            "harness": detail,
            "ghostty_grid": f"{cols}x{rows_}",
            "tmux_window": tmux_size,
            "probe_winch": probe_size,
            "screens_equal": same_screen,
            "ok": ok,
        })
    changed = len({o["ghostty_grid"] for o in observations}) == len(observations)
    return {"status": "passed" if passed and changed else "failed", "steps": observations}


# The pane asked for modifyOtherKeys 2; tmux (extended-keys-format csi-u)
# forwards these. Level 2 encodes every modified key, so Ctrl+C and Shift+Tab
# arrive as CSI u rather than as 0x03 and CSI Z.
MODIFIED_KEYS = [
    ("enter", b"\r"),
    ("shift+enter", b"\x1b[13;2u"),
    ("ctrl+enter", b"\x1b[13;5u"),
    ("alt+enter", b"\x1b[13;3u"),
    ("shift+tab", b"\x1b[9;2u"),
    ("ctrl+c", b"\x1b[99;5u"),
    ("ctrl+j", b"\x1b[106;5u"),
    ("escape", b"\x1b"),
    ("up", b"\x1b[A"),
    ("shift+up", b"\x1b[1;2A"),
    ("ctrl+left", b"\x1b[1;5D"),
]


def case_modified_keys(tmux: Tmux, viewer: Harness, events: Path) -> dict:
    steps = []
    for spec, expected in MODIFIED_KEYS:
        start = len(probe_events(events))
        viewer.cmd("key", spec)
        try:
            got = wait_for(lambda: probe_input_since(events, start), 5, f"probe input for {spec}")
        except Failure:
            got = b""
        time.sleep(0.15)
        got = probe_input_since(events, start)
        steps.append({"key": spec, "expected_hex": expected.hex(), "received_hex": got.hex(), "ok": got == expected})
    distinct = len({s["received_hex"] for s in steps}) == len(steps)
    passed = all(s["ok"] for s in steps) and distinct
    return {
        "status": "passed" if passed else "failed",
        "extended_keys": tmux.run("show-options", "-s", "extended-keys").strip(),
        "all_distinct": distinct,
        "steps": steps,
    }


def case_paste(viewer: Harness, events: Path) -> dict:
    text = "amx paste line one\nline two ✓ 'quoted' $HOME"
    start = len(probe_events(events))
    viewer.cmd("paste", text.replace("\n", "\\n"))
    try:
        wait_for(lambda: b"\x1b[201~" in probe_input_since(events, start), 10, "bracketed paste end")
    except Failure:
        pass
    got = probe_input_since(events, start)
    # Ghostty sends a pasted newline as CR, as a terminal's Enter would.
    expected = b"\x1b[200~" + text.replace("\n", "\r").encode() + b"\x1b[201~"
    alt_expected = b"\x1b[200~" + text.encode() + b"\x1b[201~"
    ok = got in (expected, alt_expected)
    return {
        "status": "passed" if ok else "failed",
        "pasted": text,
        "received_hex": got.hex(),
        "received_text": got.decode("utf-8", "backslashreplace"),
        "bracketed": got.startswith(b"\x1b[200~") and got.endswith(b"\x1b[201~"),
    }


def case_scrolling(run_dir: Path, tmux: Tmux, viewer: Harness) -> dict:
    before_mode = tmux.fmt("probe", "#{pane_in_mode}")
    viewer.cmd("scroll", "10")
    time.sleep(0.8)
    in_mode = tmux.fmt("probe", "#{pane_in_mode}")
    mode_name = tmux.fmt("probe", "#{pane_mode}")
    position = tmux.fmt("probe", "#{scroll_position}")
    seen = viewer.screen(run_dir / "scroll-ghostty.txt")
    numbers = [int(n) for n in re.findall(r"probe history line (\d{4})", seen)]
    viewer.cmd("scroll", "-100")
    time.sleep(0.8)
    # Scrolling back to the bottom leaves copy mode by itself; q only if not.
    if tmux.fmt("probe", "#{pane_in_mode}") == "1":
        viewer.cmd("key", "q")
        time.sleep(0.5)
    after_mode = tmux.fmt("probe", "#{pane_in_mode}")
    bottom = viewer.screen(run_dir / "scroll-ghostty-bottom.txt")
    passed = (
        before_mode == "0"
        and in_mode == "1"
        and mode_name == "copy-mode"
        and position.isdigit() and int(position) > 0
        and "PROBE-READY" not in seen.split("\n")[-3:]
        and after_mode == "0"
        and "PROBE-READY" in bottom
    )
    return {
        "status": "passed" if passed else "failed",
        "pane_in_mode_before": before_mode,
        "pane_in_mode_after_wheel": in_mode,
        "pane_mode": mode_name,
        "scroll_position": position,
        "visible_history_lines": [min(numbers), max(numbers)] if numbers else [],
        "pane_in_mode_after_exit": after_mode,
        "artifacts": ["scroll-ghostty.txt", "scroll-ghostty-bottom.txt"],
    }
