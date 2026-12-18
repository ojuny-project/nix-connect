import json
import os
import shutil
import socket
import sys
import tempfile
import threading
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import nixconnect_monitor as monitor


class FakeScreen:
    def __init__(self, keys=()):
        self.lines = {}
        self.keys = list(keys)
        self.refreshed = 0
        self.clears = 0
        self.erases = 0

    def getmaxyx(self):
        return 24, 80

    def erase(self):
        self.lines = {}
        self.erases += 1

    def clear(self):
        self.lines = {}
        self.clears += 1

    def addnstr(self, row, column, text, length, attr=0):
        self.lines[(row, column)] = text

    def refresh(self):
        self.refreshed += 1

    def getch(self):
        return self.keys.pop(0) if self.keys else -1

    def keypad(self, enabled):
        pass

    def timeout(self, milliseconds):
        pass

    def text(self):
        return "\n".join(value for _, value in sorted(self.lines.items()))


class ProgressTests(unittest.TestCase):
    def test_phase_progress_grows_through_the_install(self):
        phases = [
            "partitioning /dev/sda",
            "preparing template",
            "regenerating hardware",
            "building system",
            "nixos-install",
            "staging",
            "rebooting",
        ]
        fractions = [monitor.progress_fraction({"phase": phase}) for phase in phases]
        self.assertEqual(fractions, sorted(fractions))
        self.assertGreaterEqual(fractions[-1], 0.99)

    def test_state_fallback_covers_success_and_active_states(self):
        self.assertEqual(monitor.progress_fraction({"state": "queued"}), 0.0)
        self.assertEqual(monitor.progress_fraction({"state": "succeeded"}), 1.0)
        self.assertGreater(monitor.progress_fraction({"state": "verifying"}), 0.9)

    def test_status_label_prettifies_a_phase(self):
        self.assertEqual(
            monitor.status_label({"phase": "partitioning /dev/sda"}),
            "Partitioning the disk",
        )
        self.assertEqual(
            monitor.status_label({"state": "awaiting_confirmation"}),
            "Awaiting confirmation",
        )

    def test_brand_is_neutral_for_a_generic_flake(self):
        title, subtitle, _ = monitor.brand({})
        self.assertNotIn("Ojuny", title)
        self.assertNotIn("Ojuny", subtitle)

    def test_brand_uses_ojuny_only_for_an_ojuny_template(self):
        title, subtitle, _ = monitor.brand({"ojuny": True})
        self.assertIn("Ojuny", title)
        self.assertIn("Ojuny", subtitle)

    def test_select_job_ignores_terminal_dismissed_and_non_deploy_jobs(self):
        jobs = [
            {"id": "old", "kind": "deploy", "state": "installing", "created": "2026-12-13T10:00:00Z"},
            {"id": "new", "kind": "deploy", "state": "building", "created": "2026-12-13T10:01:00Z"},
            {"id": "done", "kind": "deploy", "state": "succeeded", "created": "2026-12-13T10:02:00Z"},
            {"id": "iso", "kind": "iso", "state": "building", "created": "2026-12-13T10:03:00Z"},
        ]
        self.assertEqual(monitor.select_job(jobs)["id"], "new")
        self.assertEqual(monitor.select_job(jobs, {"new"})["id"], "old")
        self.assertIsNone(monitor.select_job(jobs, {"new", "old"}))

    def test_elapsed_formats_created_time(self):
        created = "2026-12-13T10:00:00Z"
        now = monitor.datetime.datetime.fromisoformat("2026-12-13T10:01:05+00:00")
        self.assertEqual(monitor.elapsed({"created": created}, now), "1m 05s")

    def test_draw_shows_status_progress_and_brand(self):
        screen = FakeScreen()
        job = {
            "ojuny": True,
            "state": "building",
            "phase": "building system",
            "created": "2026-12-13T10:00:00Z",
        }
        fraction = monitor.draw(screen, job, 0.0, colors=False)
        text = screen.text()
        self.assertIn("Ojuny", text)
        self.assertIn("Building the system", text)
        self.assertIn("[", text)
        self.assertGreater(fraction, 0.2)

    def test_draw_stays_neutral_for_a_generic_flake(self):
        screen = FakeScreen()
        job = {
            "state": "installing",
            "phase": "installing",
            "created": "2026-12-13T10:00:00Z",
        }
        monitor.draw(screen, job, 0.0, colors=False)
        self.assertNotIn("Ojuny", screen.text())


class RedrawTests(unittest.TestCase):
    def test_redraw_due_is_periodic(self):
        self.assertTrue(monitor.redraw_due(None, 0.0))
        self.assertFalse(monitor.redraw_due(10.0, 11.0))
        self.assertTrue(monitor.redraw_due(10.0, 12.0))

    def test_draw_uses_clear_for_a_full_redraw_and_erase_otherwise(self):
        job = {
            "state": "installing",
            "phase": "installing",
            "created": "2026-12-13T10:00:00Z",
        }
        full = FakeScreen()
        monitor.draw(full, job, 0.0, colors=False, full=True)
        self.assertEqual(full.clears, 1)
        self.assertEqual(full.erases, 0)

        incremental = FakeScreen()
        monitor.draw(incremental, job, 0.0, colors=False, full=False)
        self.assertEqual(incremental.erases, 1)
        self.assertEqual(incremental.clears, 0)


class ClientTests(unittest.TestCase):
    def _serve(self, response):
        directory = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, directory, ignore_errors=True)
        path = os.path.join(directory, "control.sock")
        server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        server.bind(path)
        server.listen(1)
        server.settimeout(2)

        def serve():
            try:
                connection, _ = server.accept()
            except OSError:
                return
            connection.recv(4096)
            connection.sendall(response)
            connection.close()
            server.close()

        thread = threading.Thread(target=serve, daemon=True)
        thread.start()
        self.addCleanup(server.close)
        return path, thread

    def test_client_reads_a_job_over_the_local_socket(self):
        body = json.dumps({"id": "abc", "kind": "deploy", "state": "building"}).encode()
        response = (
            b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: "
            + str(len(body)).encode()
            + b"\r\n\r\n"
            + body
        )
        path, thread = self._serve(response)
        self.assertEqual(monitor.fetch_job(path, "abc")["state"], "building")
        thread.join(2)

    def test_client_reads_the_local_job_list(self):
        body = json.dumps([{"id": "abc"}]).encode()
        response = (
            b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: "
            + str(len(body)).encode()
            + b"\r\n\r\n"
            + body
        )
        path, thread = self._serve(response)
        self.assertEqual(monitor.list_jobs(path), [{"id": "abc"}])
        thread.join(2)


class ScreenTests(unittest.TestCase):
    def test_run_screen_exits_on_escape(self):
        job = {
            "state": "installing",
            "phase": "installing",
            "created": "2026-12-13T10:00:00Z",
        }
        original = monitor.fetch_job
        monitor.fetch_job = lambda socket_path, job_id: job
        try:
            screen = FakeScreen(keys=[27])
            final = monitor.run_screen(screen, "/tmp/unused", "abc", job)
        finally:
            monitor.fetch_job = original
        self.assertEqual(final, "abc")
        self.assertGreater(screen.refreshed, 0)
        self.assertGreater(screen.clears, 0)

    def test_run_screen_switches_to_a_new_job_after_failure(self):
        failed = {
            "id": "failed",
            "kind": "deploy",
            "state": "failed",
            "phase": "installing",
            "created": "2026-12-13T10:00:00Z",
        }
        next_job = {
            "id": "next",
            "kind": "deploy",
            "state": "building",
            "phase": "building system",
            "created": "2026-12-13T10:01:00Z",
        }
        original_fetch = monitor.fetch_job
        original_list = monitor.list_jobs
        monitor.fetch_job = lambda socket_path, job_id: next_job if job_id == "next" else failed
        monitor.list_jobs = lambda socket_path: [failed, next_job]
        try:
            screen = FakeScreen(keys=[27])
            final = monitor.run_screen(screen, "/tmp/unused", "failed", failed)
        finally:
            monitor.fetch_job = original_fetch
            monitor.list_jobs = original_list
        self.assertEqual(final, "next")
        self.assertIn("Building the system", screen.text())
        self.assertGreater(screen.clears, 0)


if __name__ == "__main__":
    unittest.main()
