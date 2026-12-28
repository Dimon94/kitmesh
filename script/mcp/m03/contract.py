from dataclasses import dataclass, field
from enum import Enum
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
from queue import Queue
from secrets import token_hex
import sys
from threading import Event as Signal, Lock, Thread
from typing import Literal, Protocol, Sequence
from urllib.parse import urlsplit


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


class Fault(str, Enum):
    MISSING_ENDPOINT = "missing_endpoint"
    TOOL_ERROR = "tool_error"
    TIMEOUT = "timeout"
    WRONG_CHALLENGE = "wrong_challenge"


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
    fault: Fault | None = None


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
    return LoopbackEndpoint(sample, work)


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


def judge_receipt(sample: Scenario, endpoint: Endpoint, received: Event | None) -> Verdict:
    events = tuple(endpoint.events())
    served = judge(sample, endpoint.connection, events)
    if not served.matched:
        return served
    return judge(sample, endpoint.connection, (*events[:-1], received) if received else events[:-1])


class LoopbackEndpoint:
    def __init__(self, sample: Scenario, work: Path):
        self.sample = sample
        self.connection = token_hex(12)
        self.version = ""
        self.calls = 0
        self.closed = Signal()
        self.lock = Lock()
        self.observed = [self.event(Stage.RUN)]
        self.outgoing = Queue()
        self.stream_open = False
        self.server = dict(sample.server)
        self.listener = ThreadingHTTPServer(("127.0.0.1", 0), handler_for(self))
        self.listener.daemon_threads = False
        origin = f"http://127.0.0.1:{self.listener.server_port}"
        if sample.protocol == "stdio":
            child = Path(__file__).with_name("stdio_peer.py").resolve()
            self.server.update(command=sys.executable, args=[
                "-I", "-B", str(child), origin + "/stdio", str(work.resolve()), *self.server["args"],
            ])
        else:
            self.server["url"] = origin + ("/mcp" if sample.protocol == "http" else "/events")
        self.thread = Thread(target=self.listener.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True)
        self.thread.start()

    def event(self, stage, **details):
        return Event(stage, self.sample.protocol, self.sample.round_id, self.connection, **details)

    def events(self):
        with self.lock:
            return tuple(self.observed)

    def close(self):
        if self.closed.is_set():
            return
        self.closed.set()
        self.outgoing.put(None)
        self.listener.shutdown()
        self.listener.server_close()
        self.thread.join()

    def stage(self):
        return tuple(Stage)[min(len(self.observed), len(Stage) - 1)]

    def reject(self, status, failure):
        self.observed.append(self.event(self.stage(), failure=failure))
        return status, None

    def authenticated(self, headers):
        return headers.get("Authorization") == "Bearer " + self.sample.variables["TEST_MCP_VALUE"]

    def open_stream(self, headers):
        with self.lock:
            if self.stream_open:
                return 409
            if not self.authenticated(headers):
                return self.reject(401, Failure.AUTH_REJECTED)[0]
            if "text/event-stream" not in headers.get("Accept", ""):
                return self.reject(406, Failure.PROTOCOL)[0]
            if self.sample.fault == Fault.MISSING_ENDPOINT:
                self.reject(200, Failure.MISSING_ENDPOINT)
                return 200
            self.stream_open = True
            self.observed.append(self.event(Stage.CONNECTION))
            return 200

    def message(self, headers, path, request):
        with self.lock:
            sample = self.sample
            if request.get("method") == "tools/call":
                self.calls += 1
            if request.get("jsonrpc") != "2.0":
                return self.reject(400, Failure.PROTOCOL)
            if sample.protocol == "sse":
                if not self.stream_open or path.query != "session=" + self.connection:
                    return 404, None
            if sample.protocol == "http" and self.version:
                if headers.get("Mcp-Session-Id") != self.connection:
                    return 404, None
                if headers.get("Mcp-Protocol-Version") != self.version:
                    return self.reject(400, Failure.PROTOCOL)
            if not self.authenticated(headers):
                return self.reject(401, Failure.AUTH_REJECTED)
            if sample.protocol == "http" and not all(kind in headers.get("Accept", "") for kind in ("application/json", "text/event-stream")):
                return self.reject(406, Failure.PROTOCOL)
            if sample.protocol == "stdio" and headers.get("X-Args-Match") != "yes":
                return self.reject(400, Failure.MISMATCH)

            if request.get("method") == "notifications/cancelled" and sample.fault == Fault.TIMEOUT:
                return 202, None
            if request.get("method") == "server/discover" and not self.version:
                return 200, dict(jsonrpc="2.0", id=request["id"], error=dict(code=-32601, message="Method not found"))
            if len(self.observed) == 1:
                self.observed.append(self.event(Stage.CONNECTION))
            method = request.get("method")
            params = request.get("params") or {}
            if method == "initialize" and not self.version and self.stage() == Stage.PROTOCOL and request.get("id") is not None:
                offered = params.get("protocolVersion")
                if sample.protocol == "sse":
                    self.version = "2024-11-05"
                elif offered in ("2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"):
                    self.version = offered
                else:
                    return self.reject(400, Failure.PROTOCOL)
                return 200, self.reply(request, {
                    "protocolVersion": self.version, "capabilities": {"tools": {}},
                    "serverInfo": {"name": "kitmesh-isolated", "version": "1"},
                })
            if not self.version:
                return self.reject(400, Failure.PROTOCOL)
            if method == "notifications/initialized" and self.stage() == Stage.PROTOCOL and "id" not in request:
                self.observed.append(self.event(Stage.PROTOCOL))
                return 202, None
            if method == "tools/list" and self.stage() == Stage.LIST and request.get("id") is not None:
                tools = [{"name": sample.tool, "inputSchema": {
                    "type": "object", "required": ["challenge"], "properties": {"challenge": {"type": "string"}},
                }}]
                self.observed.append(self.event(Stage.LIST, tools=tuple(x["name"] for x in tools)))
                return 200, self.reply(request, {"tools": tools})
            if method == "tools/call" and self.stage() == Stage.CALL and request.get("id") is not None:
                return self.call(request, params)
            return self.reject(400, Failure.PROTOCOL)

    @staticmethod
    def reply(request, result):
        return {"jsonrpc": "2.0", "id": request["id"], "result": result}

    def call(self, request, params):
        sample = self.sample
        call_id = json.dumps(request["id"])
        name = params.get("name")
        challenge = (params.get("arguments") or {}).get("challenge")
        self.observed.append(self.event(Stage.CALL, call_id=call_id, tool=name, challenge=challenge))
        if sample.fault == Fault.TIMEOUT:
            self.observed.append(self.event(Stage.RESULT, failure=Failure.TIMEOUT))
            return 0, None
        if name != sample.tool or challenge != sample.challenge or sample.fault == Fault.TOOL_ERROR:
            self.observed.append(self.event(Stage.RESULT, call_id=call_id, failure=Failure.TOOL))
            return 200, self.reply(request, {"isError": True, "content": [{"type": "text", "text": "synthetic tool failure"}]})
        returned = "wrong-challenge" if sample.fault == Fault.WRONG_CHALLENGE else sample.challenge
        self.observed.append(self.event(Stage.RESULT, call_id=call_id, challenge=returned))
        answer = {"challenge": returned}
        return 200, self.reply(request, {"content": [{"type": "text", "text": json.dumps(answer)}], "structuredContent": answer})


def handler_for(endpoint: LoopbackEndpoint):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def event(self, name, data):
            self.wfile.write(f"event: {name}\ndata: {data}\n\n".encode())
            self.wfile.flush()

        def do_GET(self):
            if endpoint.sample.protocol != "sse" or self.path != "/events":
                self.send_error(404)
                return
            status = endpoint.open_stream(self.headers)
            self.send_response(status)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            if status != 200 or endpoint.sample.fault == Fault.MISSING_ENDPOINT:
                return
            try:
                self.event("endpoint", "inbox?session=" + endpoint.connection)
                while (message := endpoint.outgoing.get()) is not None:
                    self.event("message", json.dumps(message))
            except (BrokenPipeError, ConnectionResetError):
                pass
            finally:
                with endpoint.lock:
                    endpoint.stream_open = False

        def do_POST(self):
            protocol = endpoint.sample.protocol
            path = urlsplit(self.path)
            if path.path != {"sse": "/inbox", "http": "/mcp", "stdio": "/stdio"}[protocol]:
                self.send_error(404)
                return
            raw = self.rfile.read(int(self.headers["Content-Length"]))
            request = json.loads(raw)
            status, reply = endpoint.message(self.headers, path, request)
            if status == 0:
                endpoint.closed.wait()
                return
            if status >= 400:
                self.send_error(status)
                return
            if protocol == "sse" or reply is None:
                self.send_response(202)
                self.end_headers()
                if reply is not None:
                    endpoint.outgoing.put(reply)
                return
            self.send_response(200)
            if protocol == "http" and endpoint.version:
                self.send_header("Mcp-Session-Id", endpoint.connection)
            if endpoint.sample.http_response == "event-stream":
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                self.event("message", json.dumps(reply))
            else:
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps(reply).encode())

    return Handler
