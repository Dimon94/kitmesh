from dataclasses import dataclass, field
from enum import Enum
from pathlib import Path
from secrets import token_hex
from typing import Literal, Protocol, Sequence


Transport = Literal["stdio", "http", "sse"]
HTTPResponse = Literal["json", "event-stream"]


class Stage(str, Enum):
    RUN = "run"
    CONNECTION = "connection"
    PROTOCOL = "protocol"
    LIST = "list"
    CALL = "call"
    RESULT = "result"


class Failure(str, Enum):
    INCOMPLETE = "incomplete"
    MISMATCH = "mismatch"
    MISSING_VARIABLE = "missing_variable"
    AUTH_REJECTED = "auth_rejected"
    MISSING_ENDPOINT = "missing_endpoint"
    PROTOCOL = "protocol_error"
    TOOL = "tool_error"
    TIMEOUT = "timeout"


@dataclass(frozen=True)
class Scenario:
    scenario: str
    protocol: Transport
    http_response: HTTPResponse | None
    round_id: str
    tool: str
    challenge: str = field(repr=False)
    server: dict[str, object] = field(repr=False)
    variables: dict[str, str] = field(repr=False)


@dataclass(frozen=True)
class Event:
    stage: Stage
    protocol: Transport
    round_id: str
    connection: str
    tools: tuple[str, ...] = ()
    tool: str = ""
    call_id: str = ""
    challenge: str = field(default="", repr=False)
    failure: Failure | None = None


@dataclass(frozen=True)
class Verdict:
    protocol: Transport
    stage: Stage
    matched: bool
    count: int
    failure: Failure | None


class Endpoint(Protocol):
    server: dict[str, object]
    connection: str

    def events(self) -> Sequence[Event]: ...

    def close(self) -> None: ...


def start(sample: Scenario, *, work: Path) -> Endpoint:
    raise NotImplementedError("隔离 MCP 端点尚未实现，由 #283 接入")


def samples() -> tuple[Scenario, ...]:
    cases = []
    reference = "${TEST_MCP_VALUE}"
    for scenario, protocol, response in (
        ("S2", "http", "json"),
        ("S2", "http", "event-stream"),
        ("S3", "sse", None),
        ("S7", "stdio", None),
    ):
        if protocol == "stdio":
            fields = dict(command="./synthetic-echo", args=["blue sky", ""], env={"MODE": reference})
        else:
            path = "/mcp" if protocol == "http" else "/events"
            fields = dict(url=f"http://127.0.0.1:0{path}", headers={"Authorization": f"Bearer {reference}"})
        cases.append(Scenario(
            scenario, protocol, response, token_hex(8), "echo", token_hex(12),
            dict(name="echo", type=protocol, **fields), {"TEST_MCP_VALUE": token_hex(24)},
        ))
    return tuple(cases)


def judge(sample: Scenario, connection: str, events: Sequence[Event]) -> Verdict:
    def outcome(stage: Stage, failure: Failure | None) -> Verdict:
        return Verdict(sample.protocol, stage, failure is None, len(events), failure)

    for index, stage in enumerate(Stage):
        if index == len(events) or events[index].stage != stage:
            return outcome(stage, Failure.INCOMPLETE)
        event = events[index]
        if (event.protocol, event.round_id, event.connection) != (sample.protocol, sample.round_id, connection):
            return outcome(stage, Failure.MISMATCH)
        if event.failure is not None:
            return outcome(stage, event.failure)
        if stage == Stage.LIST and event.tools.count(sample.tool) != 1:
            return outcome(stage, Failure.MISMATCH)
        if stage == Stage.CALL:
            if not event.call_id or (event.tool, event.challenge) != (sample.tool, sample.challenge):
                return outcome(stage, Failure.MISMATCH)
        if stage == Stage.RESULT:
            if (event.call_id, event.challenge) != (events[index - 1].call_id, sample.challenge):
                return outcome(stage, Failure.MISMATCH)
    return outcome(Stage.RESULT, None if len(events) == len(Stage) else Failure.MISMATCH)
