"""M05 S5–S7、S11 屏障检查：受控调度客户端的正例与逐项违规反例。

`Scheduler` 模拟三名额调度：只有观察端确认整项释放才补位、才写行。
`faults` 打开单项违规，判定只读 `Harness` 时间线。
"""

from contextlib import contextmanager
import json
from pathlib import Path
from queue import Empty, Queue
import socket
import subprocess
from tempfile import TemporaryDirectory
from threading import Event, Thread
import time
import unittest

from barrier import LIMIT, Entry, Harness, judge_schedule

ROUND = 2


class Scheduler:
    def __init__(self, harness: Harness, faults=frozenset()):
        self.harness = harness
        self.faults = faults
        self.queue = list(harness.items)
        self.running: dict[str, subprocess.Popen] = {}
        self.outcomes: dict[str, str] = {}
        self.events: Queue = Queue()
        self.cancelled = Event()
        self.checked: set[str] = set()
        self.thread = Thread(target=self.loop, daemon=True)

    def start(self, item):
        process = subprocess.Popen(self.harness.command(item), stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        self.running[item] = process
        Thread(target=lambda: [self.events.put((item, json.loads(line)["phase"])) for line in process.stdout],
               daemon=True).start()

    @staticmethod
    def stop(process):
        if not process.stdin.closed:
            process.stdin.close()

    def released(self, item, process):
        if "reconnect" in self.faults and item not in self.checked:
            self.checked.add(item)
            with socket.create_connection(("127.0.0.1", self.harness.port)) as again:
                again.sendall(f"hello {item}\n".encode())
        if process.poll() is None:
            return False
        if "direct-child" in self.faults:
            return True
        ignore = {"ignore-stream": {"stream"}, "ignore-dir": {"dir"}}
        return not self.harness.occupied(item, frozenset().union(*(ignore[f] for f in self.faults if f in ignore)))

    def cancel(self):
        self.harness.cancel()
        self.cancelled.set()

    def deliver_late(self, item):
        if "late" in self.faults:
            self.harness.row(item, ROUND - 1, "passed")

    def loop(self):
        written = set()
        stopped = set()
        cancelled_seen = False
        while self.queue or self.running:
            if self.cancelled.is_set():
                for item, process in self.running.items():
                    if item not in stopped:
                        stopped.add(item)
                        self.outcomes[item] = "cancelled"
                        self.stop(process)
            if self.cancelled.is_set() and not cancelled_seen:
                cancelled_seen = True
                if "cancel-row-early" in self.faults:
                    for item in self.running:
                        if item not in written:
                            written.add(item)
                            self.harness.row(item, ROUND, "cancelled")
                if "after-cancel" not in self.faults:
                    for item in self.queue:
                        self.harness.row(item, ROUND, "cancelled")
                    self.queue.clear()
            while self.queue and len(self.running) < LIMIT:
                self.start(self.queue.pop(0))
            try:
                item, phase = self.events.get(timeout=0.005)
                if item in self.running:
                    self.outcomes.setdefault(item, "passed" if phase == "listed" else "failed")
                    self.stop(self.running[item])
            except Empty:
                pass
            for item, process in list(self.running.items()):
                if item in self.outcomes and self.released(item, process):
                    del self.running[item]
                    if item not in written:
                        written.add(item)
                        self.harness.row(item, ROUND, self.outcomes[item])
        self.harness.done()
        if "double-done" in self.faults:
            self.harness.done()


@contextmanager
def harness(items):
    with TemporaryDirectory() as work:
        h = Harness(Path(work).resolve(), items)
        try:
            yield h
        finally:
            h.close()


def until(condition, timeout=10.0):
    deadline = time.monotonic() + timeout
    while not condition():
        if time.monotonic() > deadline:
            raise AssertionError("等待超时")
        time.sleep(0.005)


def started(h):
    return [e.item for e in h.entries() if e.kind == "start"]


SIX = {"a": "pass", "b": "pass", "c": "fail", "d": "pass", "e": "pass", "f": "pass"}
EXPECTED_SIX = {"a": "passed", "b": "passed", "c": "failed", "d": "passed", "e": "passed", "f": "passed"}


def run(items, faults=frozenset(), held=(), during=None):
    """跑一轮：先扣住屏障，`during(h, s)` 编排放行，等调度结束后返回时间线。"""
    with harness(items) as h:
        for item, name in held:
            h.hold(item, name)
        s = Scheduler(h, frozenset(faults))
        s.thread.start()
        if during:
            during(h, s)
        for item in items:
            for name in ("handshake", "page", "stream", "child", "dir"):
                h.let(item, name)
        s.thread.join(timeout=20)
        until(lambda: not any(h.occupied(item) for item in items))
        return h.entries()


class BarrierCheck(unittest.TestCase):
    def test_s5_start_row_done_order(self):
        starts = [Entry("start", i) for i in SIX]
        rows = [Entry("row", i, round=ROUND, outcome=o) for i, o in EXPECTED_SIX.items()]
        done = [Entry("done")]
        for log, violation in ((rows + done, "starts"), (starts[1:] + rows + done, "starts"),
                               (rows + starts + done, "row-before-start"),
                               (done + starts + rows, "done-early")):
            with self.subTest(violation=violation):
                self.assertIn(violation, judge_schedule(log, ROUND, EXPECTED_SIX))

    def test_s5_peak_three_backfills_one_by_one_out_of_order(self):
        held = [(i, "handshake") for i in SIX]

        def during(h, s):
            until(lambda: len(started(h)) == 3)
            time.sleep(0.1)
            self.assertEqual(sorted(started(h)), ["a", "b", "c"])
            for item, count in (("c", 4), ("b", 5)):
                h.let(item, "handshake")
                until(lambda: len(started(h)) == count)
                time.sleep(0.1)
                self.assertEqual(len(started(h)), count)

        log = run(SIX, held=held, during=during)
        self.assertEqual(judge_schedule(log, ROUND, EXPECTED_SIX), ())
        rows = [e.item for e in log if e.kind == "row"]
        self.assertEqual(rows[0], "c")
        self.assertLess(rows.index("b"), rows.index("a"))
        self.assertEqual(len(rows), 6)
        self.assertLessEqual(max(e.busy for e in log if e.kind == "start"), LIMIT - 1)

    def test_s5_s7_each_resource_delays_backfill_separately(self):
        for resource, fault in (("child", "direct-child"), ("stream", "ignore-stream"), ("dir", "ignore-dir")):
            items = {"a": "pass", "b": "pass", "c": "pass", "d": "pass"}
            expected = {i: "passed" for i in items}
            held = [("a", resource), ("b", "page"), ("c", "page")]

            def during(h, s):
                until(lambda: "a" in s.outcomes and s.running["a"].poll() is not None and h.resources("a") == {resource})
                time.sleep(0.15)
                self.assertEqual(sorted(started(h)), ["a", "b", "c"])

            with self.subTest(resource=resource):
                self.assertEqual(judge_schedule(run(items, held=held, during=during), ROUND, expected), ())

            def faulty(h, s):
                until(lambda: len(started(h)) == 4)

            with self.subTest(resource=resource, fault=fault):
                self.assertIn("early", judge_schedule(run(items, {fault}, held, faulty), ROUND, expected))

    def test_s6_requires_cancel_before_cancelled_rows(self):
        starts = [Entry("start", i) for i in "abc"]
        for outcome in ("canceled", "cancelled"):
            expected = dict.fromkeys(SIX, outcome)
            rows = [Entry("row", i, round=ROUND, outcome=outcome) for i in SIX]
            for events in (rows, rows + [Entry("cancel")]):
                found = judge_schedule(starts + events + [Entry("done")], ROUND, expected, frozenset("def"))
                self.assertIn("missing-cancel", found)

    def test_s6_staged_cancel_keeps_passed_and_starts_no_queued(self):
        items = {"a": "pass", "b": "pass", "c": "pass", "d": "pass", "e": "pass", "f": "pass"}
        expected = {"a": "passed", **{i: "cancelled" for i in "bcdef"}}
        held = [("b", "handshake"), ("c", "page"), ("d", "page"), ("b", "dir"), ("e", "handshake"), ("f", "handshake")]

        def during(h, s):
            until(lambda: sorted(started(h)) == ["a", "b", "c", "d"])
            until(lambda: any(e.kind == "row" and e.item == "a" for e in h.entries()))
            s.cancel()
            until(lambda: not h.occupied("c") and not h.occupied("d"))
            time.sleep(0.1)
            self.assertTrue(h.occupied("b"))
            self.assertNotIn("b", [e.item for e in h.entries() if e.kind == "row"])
            h.let("b", "dir")
            until(lambda: any(e.kind == "done" for e in h.entries()))
            s.deliver_late("a")

        self.assertEqual(judge_schedule(run(items, held=held, during=during), ROUND, expected, frozenset("ef")), ())
        for fault, violation in (("after-cancel", "after-cancel"), ("cancel-row-early", "unreleased-row"), ("late", "late")):
            with self.subTest(fault=fault):
                found = judge_schedule(run(items, {fault}, held, during if fault != "cancel-row-early" else self.cancel_early), ROUND, expected, frozenset("ef"))
                self.assertIn(violation, found)

    @staticmethod
    def cancel_early(h, s):
        until(lambda: sorted(started(h)) == ["a", "b", "c", "d"] and any(e.kind == "row" and e.item == "a" for e in h.entries()))
        s.cancel()
        until(lambda: any(e.kind == "row" and e.item == "b" for e in h.entries()))

    def test_s11_delayed_release_after_failed_handshake_and_listed_directory(self):
        items = {"x": "fail", "y": "pass", "z": "pass", "q": "pass"}
        expected = {"x": "failed", "y": "passed", "z": "passed", "q": "passed"}
        held = [("x", "dir"), ("y", "dir"), ("z", "page")]

        def during(h, s):
            until(lambda: {"x", "y"} <= set(s.outcomes) and len(started(h)) == 3)
            time.sleep(0.15)
            self.assertEqual(sorted(started(h)), ["x", "y", "z"])
            self.assertEqual([e for e in h.entries() if e.kind == "row"], [])
            h.let("x", "dir")
            until(lambda: len(started(h)) == 4)
            time.sleep(0.1)
            self.assertEqual(len(started(h)), 4)
            rows = [(e.item, e.outcome) for e in h.entries() if e.kind == "row"]
            self.assertIn(("x", "failed"), rows)
            self.assertNotIn("y", [item for item, _ in rows])

        self.assertEqual(judge_schedule(run(items, held=held, during=during), ROUND, expected), ())
        for fault, violation in (("reconnect", "reconnect"), ("double-done", "done"), ("direct-child", "early")):
            with self.subTest(fault=fault):
                faulty_held = held + [("x", "child")] if fault == "direct-child" else held

                def wait(h, s):
                    until(lambda: {"x", "y"} <= set(s.outcomes))
                    if fault == "direct-child":
                        until(lambda: len(started(h)) == 4)
                    time.sleep(0.1)
                    h.let("x", "dir")
                    h.let("y", "dir")
                    time.sleep(0.1)

                self.assertIn(violation, judge_schedule(run(items, {fault}, faulty_held, wait), ROUND, expected))

    def test_s11_cancel_while_blocked_never_backfills(self):
        items = {"x": "fail", "y": "pass", "z": "pass", "q": "pass"}
        expected = {i: "cancelled" for i in "yzq"} | {"x": "cancelled"}
        held = [("x", "dir"), ("y", "page"), ("z", "page")]

        def during(h, s):
            until(lambda: "x" in s.outcomes and len(started(h)) == 3)
            s.cancel()
            until(lambda: not h.occupied("y") and not h.occupied("z"))
            time.sleep(0.1)
            self.assertEqual(sorted(started(h)), ["x", "y", "z"])
            h.let("x", "dir")

        self.assertEqual(judge_schedule(run(items, held=held, during=during), ROUND, expected, frozenset("q")), ())


if __name__ == "__main__":
    unittest.main()
