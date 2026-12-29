"""M05（#304）对端合成夹具：只列举、不调用的连接测试观察样本。

每个事件带轮次、连接、页和阶段，使对端能区分列举与调用、错轮与正确连接。
本文件只冻结形态与读回，不做通过判定；判定器归后续票。
零进程、零网络、零个人配置读取。
"""

from dataclasses import dataclass, field
from enum import Enum


class Stage(str, Enum):
    CONNECTION = "connection"
    PROTOCOL = "protocol"
    LIST = "list"
    CALL = "call"
    RESULT = "result"
    RELEASE = "release"


@dataclass(frozen=True)
class Event:
    stage: Stage
    round: int
    connection: str
    page: int = 0
    cursor: str | None = None
    next_cursor: str | None = None
    tools: tuple[str, ...] = ()
    blocked: tuple[str, ...] = ()
    failure: str | None = None


@dataclass(frozen=True)
class Fixture:
    name: str
    scenario: str
    round: int
    connection: str
    events: tuple[Event, ...] = field(default_factory=tuple)


@dataclass(frozen=True)
class Observation:
    complete: bool
    pages: int
    tools: tuple[str, ...]
    calls: int
    foreign: int
    released: bool
    blocked: tuple[str, ...]


def observe(fixture: Fixture) -> Observation:
    """按夹具声明的轮次与连接读回事件；其余归为 foreign。"""
    own = [e for e in fixture.events if (e.round, e.connection) == (fixture.round, fixture.connection)]
    pages = [e for e in own if e.stage is Stage.LIST]
    release = [e for e in own if e.stage is Stage.RELEASE]
    return Observation(
        complete=bool(pages) and pages[-1].next_cursor is None,
        pages=len(pages),
        tools=tuple(t for e in pages for t in e.tools),
        calls=sum(e.stage in (Stage.CALL, Stage.RESULT) for e in fixture.events),
        foreign=len(fixture.events) - len(own),
        released=bool(release) and not release[-1].blocked,
        blocked=release[-1].blocked if release else (),
    )


def _handshake(round: int, connection: str) -> tuple[Event, ...]:
    return (Event(Stage.CONNECTION, round, connection), Event(Stage.PROTOCOL, round, connection))


def fixtures() -> list[Fixture]:
    c = "conn-a"
    released = Event(Stage.RELEASE, 1, c)
    return [
        Fixture("empty-tools", "M05-S2", 1, c, (*_handshake(1, c), Event(Stage.LIST, 1, c, page=1), released)),
        Fixture("two-pages", "M05-S2", 1, c, (
            *_handshake(1, c),
            Event(Stage.LIST, 1, c, page=1, next_cursor="p2", tools=("search",)),
            Event(Stage.LIST, 1, c, page=2, cursor="p2", tools=("fetch",)),
            released,
        )),
        Fixture("missing-page", "M05-S3", 1, c, (
            *_handshake(1, c),
            Event(Stage.LIST, 1, c, page=1, next_cursor="p2", tools=("search",)),
            released,
        )),
        Fixture("wrong-round", "M05-S6", 2, c, (
            *_handshake(1, c),
            Event(Stage.LIST, 1, c, page=1, tools=("stale",)),
            *_handshake(2, c),
            Event(Stage.LIST, 2, c, page=1, tools=("fresh",)),
            Event(Stage.RELEASE, 2, c),
        )),
        Fixture("wrong-connection", "M05-S1", 1, c, (
            *_handshake(1, "conn-b"),
            Event(Stage.LIST, 1, "conn-b", page=1, tools=("search",)),
        )),
        Fixture("blocked-release", "M05-S11", 1, c, (
            *_handshake(1, c),
            Event(Stage.LIST, 1, c, page=1, tools=("search",)),
            Event(Stage.RELEASE, 1, c, blocked=("directory",)),
        )),
        Fixture("call-violation", "M05-S1", 1, c, (
            *_handshake(1, c),
            Event(Stage.LIST, 1, c, page=1, tools=("search",)),
            Event(Stage.CALL, 1, c),
            Event(Stage.RESULT, 1, c),
            released,
        )),
    ]
