"""Full-screen deployment monitor for the nix-connect deploytarget ISO."""

import argparse
import curses
import datetime
import http.client
import json
import socket
import subprocess
import sys
import time
from urllib.parse import quote

FULL_REDRAW_SECONDS = 2.0

ACTIVE_STATES = frozenset({
    "queued",
    "preparing",
    "building",
    "staged",
    "copying",
    "handing_off",
    "installing",
    "activating",
    "awaiting_confirmation",
    "confirming",
    "verifying",
})

TERMINAL_STATES = frozenset({
    "succeeded",
    "failed",
    "rolled_back",
    "cancelled",
    "interrupted",
})

STATE_LABELS = {
    "queued": "Queued",
    "preparing": "Preparing",
    "building": "Building the system",
    "staged": "Build complete",
    "copying": "Copying the closure",
    "handing_off": "Handing off",
    "installing": "Installing",
    "activating": "Activating the new system",
    "awaiting_confirmation": "Awaiting confirmation",
    "confirming": "Confirming",
    "verifying": "Verifying",
    "succeeded": "Installation complete",
    "failed": "Installation failed",
    "rolled_back": "Rolled back",
    "cancelled": "Cancelled",
    "interrupted": "Interrupted",
}

PHASE_LABELS = (
    ("partitioning", "Partitioning the disk"),
    ("preparing template", "Preparing the template"),
    ("regenerating hardware", "Regenerating hardware"),
    ("building system", "Building the system"),
    ("nixos-install", "Installing NixOS"),
    ("installing", "Installing the system"),
    ("staging", "Staging the target"),
    ("rebooting", "Rebooting"),
)

PHASE_POINTS = (
    ("partitioning", 0.03),
    ("preparing template", 0.10),
    ("regenerating hardware", 0.20),
    ("building system", 0.30),
    ("nixos-install", 0.85),
    ("installing", 0.35),
    ("staging", 0.97),
    ("rebooting", 0.99),
)

STATE_POINTS = {
    "queued": 0.0,
    "preparing": 0.02,
    "building": 0.20,
    "staged": 0.80,
    "copying": 0.85,
    "handing_off": 0.88,
    "installing": 0.10,
    "activating": 0.90,
    "awaiting_confirmation": 0.92,
    "confirming": 0.94,
    "verifying": 0.97,
    "succeeded": 1.0,
}


def _lower(value):
    return (value or "").strip().lower()


def state_label(state):
    key = _lower(state)
    return STATE_LABELS.get(key, key.replace("_", " ").title() or "Waiting")


def status_label(job):
    phase = _lower(job.get("phase"))
    for prefix, label in PHASE_LABELS:
        if phase.startswith(prefix):
            return label
    return state_label(job.get("state"))


def progress_fraction(job):
    phase_fraction = 0.0
    phase = _lower(job.get("phase"))
    for prefix, fraction in PHASE_POINTS:
        if phase.startswith(prefix):
            phase_fraction = fraction
            break
    state_fraction = STATE_POINTS.get(_lower(job.get("state")), 0.0)
    return max(phase_fraction, state_fraction)


def brand(job):
    if job.get("ojuny"):
        return "Ojuny", "Ojuny installer", 1
    return "System deployment", "Deploying the system", 0


def format_elapsed(seconds):
    seconds = max(0, int(seconds))
    if seconds < 60:
        return "{}s".format(seconds)
    minutes, seconds = divmod(seconds, 60)
    if minutes < 60:
        return "{}m {:02d}s".format(minutes, seconds)
    hours, minutes = divmod(minutes, 60)
    return "{}h {:02d}m".format(hours, minutes)


def elapsed(job, now=None):
    created = job.get("created") or ""
    try:
        start = datetime.datetime.fromisoformat(created.replace("Z", "+00:00"))
    except ValueError:
        return "unknown"
    if now is None:
        now = datetime.datetime.now(start.tzinfo) if start.tzinfo else datetime.datetime.now()
    return format_elapsed((now - start).total_seconds())


class _UnixConnection(http.client.HTTPConnection):
    def __init__(self, socket_path, timeout=2.0):
        super().__init__("localhost", timeout=timeout)
        self._socket_path = socket_path

    def connect(self):
        client = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        client.settimeout(self.timeout)
        client.connect(self._socket_path)
        self.sock = client


def _request(socket_path, path, timeout=2.0):
    connection = _UnixConnection(socket_path, timeout)
    try:
        connection.request("GET", path)
        response = connection.getresponse()
        data = response.read()
        if response.status != 200:
            raise OSError(
                "local control request failed: {} {}".format(response.status, response.reason)
            )
        return json.loads(data.decode("utf-8"))
    finally:
        connection.close()


def list_jobs(socket_path):
    jobs = _request(socket_path, "/v1/jobs/local")
    return jobs if isinstance(jobs, list) else []


def fetch_job(socket_path, job_id):
    job = _request(socket_path, "/v1/jobs/" + quote(job_id, safe=""))
    if not isinstance(job, dict):
        raise ValueError("the local control API did not return a job")
    return job


def is_deploy_job(job):
    return job.get("kind") in ("deploy", "install")


def select_job(jobs, dismissed=()):
    dismissed = set(dismissed)
    candidates = [
        job
        for job in jobs
        if isinstance(job, dict)
        and is_deploy_job(job)
        and job.get("state") in ACTIVE_STATES
        and job.get("id") not in dismissed
    ]
    candidates.sort(key=lambda job: job.get("created") or "", reverse=True)
    return candidates[0] if candidates else None


def switch_tty(number):
    try:
        subprocess.run(
            ["chvt", str(number)],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
    except OSError:
        pass


def _put(screen, row, column, text, attr=0):
    height, width = screen.getmaxyx()
    if row < 0 or row >= height or column >= width - 1:
        return
    try:
        screen.addnstr(row, column, str(text), width - column - 1, attr)
    except curses.error:
        pass


def draw(screen, job, last_fraction=0.0, colors=False, full=False):
    height, width = screen.getmaxyx()
    if full:
        screen.clear()
    else:
        screen.erase()
    title, subtitle, accent = brand(job)
    accent_attr = curses.color_pair(accent) if colors and accent else 0
    error_attr = curses.color_pair(2) if colors else 0

    _put(screen, 0, 0, " " + title + " ", curses.A_REVERSE | curses.A_BOLD)
    _put(screen, 0, max(0, width - 18), " deploy monitor ", curses.A_REVERSE)
    _put(screen, 2, 2, subtitle, curses.A_BOLD | accent_attr)
    status_attr = curses.color_pair(3) if colors and job.get("state") == "succeeded" else 0
    _put(screen, 4, 2, "Status: " + status_label(job), curses.A_BOLD | status_attr)
    _put(screen, 5, 2, "Phase:  " + (job.get("phase") or state_label(job.get("state"))), curses.A_DIM)

    fraction = max(last_fraction, progress_fraction(job))
    bar_width = max(10, width - 28)
    filled = int(bar_width * min(1.0, fraction))
    bar = "[" + "#" * filled + "." * (bar_width - filled) + "]"
    _put(screen, 7, 2, bar)
    _put(screen, 7, 6 + bar_width, " {:3d}%".format(int(fraction * 100)))

    _put(screen, 9, 2, "Elapsed: " + elapsed(job))

    error = job.get("error") or ""
    row = 11
    if error:
        for line in error.splitlines()[-4:]:
            _put(screen, row, 2, line, error_attr)
            row += 1
    elif job.get("state") in TERMINAL_STATES:
        _put(screen, row, 2, state_label(job.get("state")), error_attr)

    _put(screen, height - 1, 0, " esc exit   do not power off ", curses.A_REVERSE)
    screen.refresh()
    return fraction


def _setup(screen):
    try:
        curses.curs_set(0)
    except curses.error:
        pass
    screen.keypad(True)
    screen.timeout(400)
    colors = False
    try:
        curses.start_color()
        curses.use_default_colors()
        curses.init_pair(1, curses.COLOR_CYAN, -1)
        curses.init_pair(2, curses.COLOR_RED, -1)
        curses.init_pair(3, curses.COLOR_GREEN, -1)
        colors = curses.has_colors()
    except curses.error:
        pass
    return colors


def redraw_due(last_full, now):
    return last_full is None or now - last_full >= FULL_REDRAW_SECONDS


def run_screen(screen, socket_path, job_id, job):
    colors = _setup(screen)
    last_fraction = 0.0
    last_full = None
    while True:
        try:
            job = fetch_job(socket_path, job_id)
        except (OSError, ValueError, http.client.HTTPException):
            pass
        if job.get("state") in TERMINAL_STATES:
            try:
                next_job = select_job(list_jobs(socket_path), {job_id})
            except (OSError, ValueError, http.client.HTTPException):
                next_job = None
            if next_job is not None:
                job_id = next_job["id"]
                job = next_job
                last_fraction = 0.0
                last_full = None
        now = time.monotonic()
        full = redraw_due(last_full, now)
        if full:
            last_full = now
        last_fraction = draw(screen, job, last_fraction, colors, full)
        key = screen.getch()
        if key == 27:
            return job_id
        if key == curses.KEY_RESIZE:
            last_full = None


def monitor(socket_path, requested_job=None):
    dismissed = set()
    while True:
        job = None
        if requested_job and requested_job not in dismissed:
            try:
                job = fetch_job(socket_path, requested_job)
            except (OSError, ValueError, http.client.HTTPException):
                job = None
        if job is None:
            try:
                job = select_job(list_jobs(socket_path), dismissed)
            except (OSError, ValueError, http.client.HTTPException):
                job = None
        if job is None:
            time.sleep(1)
            continue
        job_id = job["id"]
        switch_tty(2)
        finished_job = job_id
        try:
            finished_job = curses.wrapper(
                lambda screen: run_screen(screen, socket_path, job_id, job)
            )
        finally:
            switch_tty(1)
        dismissed.add(finished_job)
        if requested_job:
            requested_job = None


def main(argv=None):
    parser = argparse.ArgumentParser(description="nix-connect deploy monitor")
    parser.add_argument("--socket", default="/run/nix-connect/control.sock")
    parser.add_argument("--job", default="")
    args = parser.parse_args(argv)
    try:
        monitor(args.socket, args.job or None)
    except KeyboardInterrupt:
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main())
