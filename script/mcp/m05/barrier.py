"""M05（#304）S5–S7、S11 屏障观察：名额、补位、取消、迟到事件与释放。

`Harness` 为每个 ID 布五道屏障：`handshake`、`page`、`stream`、`child`、`dir`。
默认全部放行；`hold` 扣住、`let` 放行。对端见 `barrier_peer.py`。

观察端独立判定占用，不信客户端：一项在流未关、延迟后代存活、目录仍在
任一成立时都算占用；直接子进程退出不代表释放。
每次新连接登记启动并记下当时其他项的占用数；客户端经 `row`、`done`、`cancel`
上报行结果、完成与取消，观察端同时记下该项是否已释放。

`judge_schedule` 只读这份时间线，返回违规类别：
`early` 名额未释放就补位；`reconnect` 同 ID 新连接；`after-cancel` 取消后启动；
`missing-cancel` 取消前写取消行；`queued-start` 应排队的项被启动；`late` 旧轮事件写入；`duplicate` 同项多行；
`unreleased-row` 释放前写行；`outcome` 行结果不符；`done` 完成次数不为一；
`starts` 启动集合不符；`row-before-start` 未启动就写行；`done-early` 未全部写行或释放就完成。
"""

from dataclasses import dataclass
import os
from pathlib import Path
import socket
import sys
from threading import Lock, Thread

GATES = ("handshake", "page", "stream", "child", "dir")
LIMIT = 3
PEER = str(Path(__file__).with_name("barrier_peer.py").resolve())


@dataclass(frozen=True)
class Entry:
    kind: str
    item: str = ""
    busy: int = 0
    round: int = 0
    outcome: str = ""
    released: bool = True


class Harness:
    def __init__(self, work: Path, items: dict[str, str]):
        self.work = work
        self.items = items
        for name in ("gates", "dirs", "streams", "children", "stopping"):
            (work / name).mkdir()
        for item in items:
            for name in GATES:
                self.let(item, name)
        self.lock = Lock()
        self.log: list[Entry] = []
        self.streams: set[str] = set()
        self.listener = socket.create_server(("127.0.0.1", 0))
        self.port = self.listener.getsockname()[1]
        Thread(target=self.accept, daemon=True).start()

    def hold(self, item, name):
        (self.work / "gates" / f"{item}.{name}").unlink(missing_ok=True)

    def let(self, item, name):
        (self.work / "gates" / f"{item}.{name}").touch()

    def command(self, item) -> list[str]:
        return [sys.executable, "-I", "-B", PEER, "peer", str(self.port), str(self.work), item, self.items[item]]

    def accept(self):
        while True:
            try:
                connection, _ = self.listener.accept()
            except OSError:
                return
            Thread(target=self.serve, args=(connection,), daemon=True).start()

    def serve(self, connection):
        with connection:
            item = connection.makefile().readline().split()[1]
            with self.lock:
                busy = sum(bool(self.resources(other)) for other in self.items if other != item)
                self.streams.add(item)
                self.log.append(Entry("start", item, busy))
            connection.recv(1)
            with self.lock:
                self.streams.discard(item)

    def resources(self, item) -> set[str]:
        held = set()
        if item in self.streams:
            held.add("stream")
        if (self.work / "dirs" / item).exists():
            held.add("dir")
        pid = self.work / "children" / item
        if pid.exists():
            try:
                os.kill(int(pid.read_text()), 0)
                held.add("child")
            except ProcessLookupError:
                pass
        return held

    def occupied(self, item, ignore=frozenset()) -> bool:
        with self.lock:
            return bool(self.resources(item) - ignore)

    def row(self, item, round, outcome):
        with self.lock:
            self.log.append(Entry("row", item, round=round, outcome=outcome, released=not self.resources(item)))

    def cancel(self):
        with self.lock:
            self.log.append(Entry("cancel"))

    def done(self):
        with self.lock:
            busy = any(self.resources(item) for item in self.items)
            self.log.append(Entry("done", released=not busy))

    def entries(self) -> tuple[Entry, ...]:
        with self.lock:
            return tuple(self.log)

    def close(self):
        for item in self.items:
            for name in GATES:
                self.let(item, name)
        self.listener.close()


def judge_schedule(log, round: int, expected: dict[str, str], queued=frozenset()) -> tuple[str, ...]:
    found = set()
    starts = [e for e in log if e.kind == "start"]
    rows = [e for e in log if e.kind == "row"]
    cancelled = next((i for i, e in enumerate(log) if e.kind == "cancel"), len(log))
    if any(e.kind == "row" and e.round == round and e.outcome in ("canceled", "cancelled")
           for e in log[:cancelled]):
        found.add("missing-cancel")
    if any(e.busy >= LIMIT for e in starts):
        found.add("early")
    if len({e.item for e in starts}) != len(starts):
        found.add("reconnect")
    if any(e.kind == "start" for e in log[cancelled:]):
        found.add("after-cancel")
    started = set()
    for e in log:
        if e.kind == "start":
            started.add(e.item)
        elif e.kind == "row" and e.round == round and e.item not in queued and e.item not in started:
            found.add("row-before-start")
    if started != expected.keys() - queued:
        found.add("starts")
    if queued & started:
        found.add("queued-start")
    if any(e.round != round for e in rows):
        found.add("late")
    current = [e for e in rows if e.round == round]
    if len({e.item for e in current}) != len(current):
        found.add("duplicate")
    if any(not e.released for e in rows):
        found.add("unreleased-row")
    if {e.item: e.outcome for e in current} != expected:
        found.add("outcome")
    done = [e for e in log if e.kind == "done"]
    if len(done) != 1:
        found.add("done")
    if any(not e.released for e in done) or (done and log[-1].kind != "done"):
        found.add("done-early")
    return tuple(sorted(found))
