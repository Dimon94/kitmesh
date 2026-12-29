"""M05（#304）S1–S4、S8 列举对端：只列举、不调用的环回 MCP 端点。

接口沿用 #283 的形状：`samples()`、`start(sample, *, work)`、`Endpoint.events()`、`close()`。
事件用 `fixtures.Event`，按轮次与连接标识登记连接、握手、每页列举与释放；
另记每个请求的方法与游标、新连接数与 stdio 进程数。

`judge_list` 只看端点读回，不收客户端回执：出现调用即拒绝；错连接、自动重发、
错误游标、缺页、半页后失败都不能通过。故障按阶段注入，判定报出阶段与类别。
"""

from dataclasses import dataclass, field
from enum import Enum
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
from queue import Empty, Queue
import select
import socket
from secrets import token_hex
import sys
from threading import Event as Signal, Lock, Thread
from typing import Literal
from urllib.parse import urlsplit

from fixtures import Event, Stage

Transport = Literal["stdio", "http", "sse"]
REFERENCE = "${TEST_MCP_VALUE}"


class Fault(str, Enum):
    REFUSED = "refused"
    MISSING_ENDPOINT = "missing_endpoint"
    PROTOCOL = "protocol_error"
    REPEAT_CURSOR = "repeat_cursor"
    TIMEOUT = "timeout"
    INIT_401 = "init_401"
    INIT_403 = "init_403"
    LIST_401 = "list_401"
    LIST_403 = "list_403"


AUTH = {Fault.INIT_401: (401, "auth_rejected"), Fault.INIT_403: (403, "forbidden"),
        Fault.LIST_401: (401, "auth_rejected"), Fault.LIST_403: (403, "forbidden")}


def tool(name, description=None, required=(), optional=()):
    schema = {"type": "object", "properties": {p: {"type": "string"} for p in (*required, *optional)}}
    if required:
        schema["required"] = list(required)
    entry = {"name": name, "inputSchema": schema}
    if description is not None:
        entry["description"] = description
    return entry


SEARCH = tool("search", "按关键词检索合成文档。", required=("query",), optional=("limit",))
FETCH = tool("fetch", "读取一篇合成文档。", required=("id",))
BOUNDARY = (
    tool("long-description", "长" * 300, required=("a",)),
    tool("multiline", "第一行\n第二行\n\n第四行"),
    tool("no-description"),
    tool("many-params", "参数很多。", required=tuple(f"r{i}" for i in range(6)), optional=tuple(f"o{i}" for i in range(6))),
)


@dataclass(frozen=True)
class Sample:
    name: str
    scenario: str
    protocol: Transport
    http_response: Literal["json", "event-stream"] | None
    round: int
    pages: tuple[tuple[dict, ...], ...]
    fault: Fault | None = None
    token: str = field(default_factory=lambda: token_hex(24), repr=False)

    @property
    def tools(self) -> tuple[str, ...]:
        return tuple(t["name"] for page in self.pages for t in page)


def samples() -> tuple[Sample, ...]:
    two = ((SEARCH,), (FETCH, *BOUNDARY))
    return (
        Sample("stdio-round-1", "M05-S1", "stdio", None, 1, ((SEARCH,),)),
        Sample("stdio-round-2", "M05-S1", "stdio", None, 2, ((FETCH,),)),
        Sample("http-json-two-pages", "M05-S2", "http", "json", 1, two),
        Sample("http-stream-two-pages", "M05-S2", "http", "event-stream", 1, two),
        Sample("http-empty", "M05-S2", "http", "json", 1, ((),)),
        Sample("sse-relative", "M05-S2", "sse", None, 1, two),
        Sample("refused", "M05-S3", "http", "json", 1, two, Fault.REFUSED),
        Sample("missing-endpoint", "M05-S3", "sse", None, 1, two, Fault.MISSING_ENDPOINT),
        Sample("protocol-mismatch", "M05-S3", "http", "json", 1, two, Fault.PROTOCOL),
        Sample("repeat-cursor", "M05-S3", "http", "json", 1, two, Fault.REPEAT_CURSOR),
        Sample("list-timeout", "M05-S3", "http", "json", 1, two, Fault.TIMEOUT),
        Sample("init-401", "M05-S4", "http", "json", 1, two, Fault.INIT_401),
        Sample("init-403", "M05-S4", "http", "json", 1, two, Fault.INIT_403),
        Sample("list-401", "M05-S4", "http", "json", 1, two, Fault.LIST_401),
        Sample("list-403", "M05-S4", "http", "event-stream", 1, two, Fault.LIST_403),
    )


@dataclass(frozen=True)
class ListVerdict:
    stage: Stage
    failure: str | None
    matched: bool
    requests: int


def judge_list(sample: Sample, endpoint: "Endpoint") -> ListVerdict:
    events = endpoint.events()
    requests = endpoint.requests()

    def outcome(stage, failure):
        return ListVerdict(stage, failure, failure is None, len(requests))

    if any(e.stage in (Stage.CALL, Stage.RESULT) for e in events) or any(m == "tools/call" for m, _ in requests):
        return outcome(Stage.CALL, "call")
    foreign = [e for e in events if (e.round, e.connection) != (sample.round, endpoint.connection)]
    if foreign:
        return outcome(foreign[0].stage, "mismatch")
    if len(set(requests)) != len(requests):
        return outcome(events[-1].stage if events else Stage.CONNECTION, "resent")
    failed = [e for e in events if e.failure]
    if failed:
        return outcome(failed[0].stage, failed[0].failure)
    expected = (Stage.CONNECTION, Stage.PROTOCOL)
    for index, stage in enumerate(expected):
        if len(events) <= index or events[index].stage is not stage:
            return outcome(stage, "incomplete")
    pages = [e for e in events[2:] if e.stage is Stage.LIST]
    cursor = None
    for number, page in enumerate(pages, 1):
        if (page.page, page.cursor) != (number, cursor):
            return outcome(Stage.LIST, "mismatch")
        cursor = page.next_cursor
    if len(pages) != len(sample.pages) or cursor is not None:
        return outcome(Stage.LIST, "incomplete")
    if tuple(t for p in pages for t in p.tools) != sample.tools:
        return outcome(Stage.LIST, "mismatch")
    if events[2 + len(pages):] != (Event(Stage.RELEASE, sample.round, endpoint.connection),):
        return outcome(Stage.RELEASE, "incomplete")
    return outcome(Stage.RELEASE, None)


class Endpoint:
    def __init__(self, sample: Sample, work: Path):
        self.sample = sample
        self.connection = token_hex(12)
        self.version = ""
        self.lock = Lock()
        self.closed = Signal()
        self.observed: list[Event] = []
        self.sent: list[tuple[str, str | None]] = []
        self.connections = 0
        self.pids: set[str] = set()
        self.stdio_pid = None
        self.outgoing: Queue = Queue()
        self.stream_open = False
        self.listener = ThreadingHTTPServer(("127.0.0.1", 0), handler_for(self))
        origin = f"http://127.0.0.1:{self.listener.server_port}"
        if sample.fault == Fault.REFUSED:
            with socket.create_server(("127.0.0.1", 0)) as spare:
                origin = f"http://127.0.0.1:{spare.getsockname()[1]}"
        base = dict(name=sample.name, type=sample.protocol)
        if sample.protocol == "stdio":
            peer = str(Path(__file__).with_name("list_stdio_peer.py").resolve())
            self.server = dict(base, command=sys.executable, args=["-I", "-B", peer, origin + "/stdio"],
                               env={"MODE": REFERENCE})
        else:
            self.server = dict(base, url=origin + ("/mcp" if sample.protocol == "http" else "/events"),
                               headers={"Authorization": f"Bearer {REFERENCE}"})
        self.variables = {"TEST_MCP_VALUE": sample.token}
        self.thread = Thread(target=self.listener.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True)
        self.thread.start()

    def events(self) -> tuple[Event, ...]:
        with self.lock:
            return tuple(self.observed)

    def requests(self) -> tuple[tuple[str, str | None], ...]:
        with self.lock:
            return tuple(self.sent)

    def readback(self) -> dict[str, int]:
        with self.lock:
            return dict(requests=len(self.sent), connections=self.connections, processes=len(self.pids),
                        calls=sum(m == "tools/call" for m, _ in self.sent))

    def close(self) -> None:
        if self.closed.is_set():
            return
        self.closed.set()
        self.outgoing.put(None)
        self.listener.shutdown()
        self.listener.server_close()
        self.thread.join()

    def record(self, stage, connection=None, **details):
        self.observed.append(Event(stage, self.sample.round, connection or self.connection, **details))

    def contact(self):
        if not self.observed:
            self.record(Stage.CONNECTION)

    def authenticated(self, headers):
        return headers.get("Authorization") == "Bearer " + self.sample.token

    def open_stream(self, headers):
        with self.lock:
            self.sent.append(("GET", None))
            if self.stream_open:
                return 409
            if not self.authenticated(headers):
                self.record(Stage.CONNECTION, failure="auth_rejected")
                return 401
            if self.sample.fault == Fault.MISSING_ENDPOINT:
                self.record(Stage.CONNECTION, failure="missing_endpoint")
                return 200
            self.stream_open = True
            self.contact()
            return 200

    def stream_closed(self):
        with self.lock:
            self.stream_open = False
            if self.observed and not self.observed[-1].failure:
                self.record(Stage.RELEASE)

    def matches_stdio(self, headers):
        pid = headers.get("X-Peer-Pid", "")
        self.pids.add(pid)
        if self.stdio_pid is None:
            self.stdio_pid = pid
        return pid.isdecimal() and pid == self.stdio_pid

    def released(self, headers):
        with self.lock:
            if self.sample.protocol == "stdio" and not self.matches_stdio(headers):
                self.record(Stage.RELEASE, failure="mismatch")
                return 409
            if self.sample.protocol == "http":
                self.sent.append(("DELETE", None))
                if headers.get("Mcp-Session-Id") != self.connection:
                    self.record(Stage.RELEASE, headers.get("Mcp-Session-Id") or "missing", failure="mismatch")
                    return 404
            self.record(Stage.RELEASE)
            return 200

    def message(self, headers, path, request):
        with self.lock:
            sample = self.sample
            method = request.get("method")
            params = request.get("params") or {}
            self.sent.append((method, params.get("cursor")))
            if sample.protocol == "stdio" and not self.matches_stdio(headers):
                self.record(Stage.LIST if method == "tools/list" else Stage.PROTOCOL, failure="mismatch")
                if "id" not in request:
                    return 202, None
                return 200, dict(jsonrpc="2.0", id=request["id"], error=dict(code=-32600, message="进程不匹配"))
            if method == "tools/call":
                self.record(Stage.CALL)
                return 200, dict(jsonrpc="2.0", id=request.get("id"), error=dict(code=-32601, message="列举测试不接受调用"))
            if sample.protocol == "sse" and (not self.stream_open or path.query != "session=" + self.connection):
                self.record(Stage.LIST, path.query or "missing", failure="mismatch")
                return 404, None
            if sample.protocol == "http" and self.version and headers.get("Mcp-Session-Id") != self.connection:
                self.record(Stage.LIST, headers.get("Mcp-Session-Id") or "missing", failure="mismatch")
                return 404, None
            if not self.authenticated(headers):
                self.contact()
                self.record(Stage.PROTOCOL, failure="auth_rejected")
                return 401, None
            self.contact()
            if method == "initialize" and not self.version:
                if sample.fault in (Fault.INIT_401, Fault.INIT_403):
                    status, failure = AUTH[sample.fault]
                    self.record(Stage.PROTOCOL, failure=failure)
                    return status, None
                if sample.fault == Fault.PROTOCOL:
                    self.record(Stage.PROTOCOL, failure="protocol_error")
                    return 200, dict(jsonrpc="2.0", id=request["id"], error=dict(code=-32602, message="Unsupported protocol version"))
                self.version = "2024-11-05" if sample.protocol == "sse" else params.get("protocolVersion", "")
                return 200, self.reply(request, {
                    "protocolVersion": self.version, "capabilities": {"tools": {}},
                    "serverInfo": {"name": "kitmesh-m05", "version": "1"},
                })
            if method == "notifications/initialized" and self.version:
                self.record(Stage.PROTOCOL)
                return 202, None
            if method == "notifications/cancelled":
                return 202, None
            if method == "tools/list" and self.version:
                return self.page(request, params.get("cursor"))
            self.record(Stage.PROTOCOL, failure="protocol_error")
            return 400, None

    def page(self, request, cursor):
        sample = self.sample
        number = 1 if cursor is None else int(cursor[1:]) if cursor[1:].isdigit() and cursor[0] == "p" else 0
        if not 1 <= number <= len(sample.pages):
            self.record(Stage.LIST, cursor=cursor, failure="mismatch")
            return 200, dict(jsonrpc="2.0", id=request["id"], error=dict(code=-32602, message="Invalid cursor"))
        if number == 1 and sample.fault in (Fault.LIST_401, Fault.LIST_403):
            status, failure = AUTH[sample.fault]
            self.record(Stage.LIST, page=1, failure=failure)
            return status, None
        if number == 2 and sample.fault == Fault.TIMEOUT:
            self.record(Stage.LIST, page=2, cursor=cursor, failure="timeout")
            return 0, None
        following = f"p{number + 1}" if number < len(sample.pages) else None
        failure = None
        if number == 2 and sample.fault == Fault.REPEAT_CURSOR:
            following, failure = cursor, "repeat_cursor"
        tools = sample.pages[number - 1]
        self.record(Stage.LIST, page=number, cursor=cursor, next_cursor=following,
                    tools=tuple(t["name"] for t in tools), failure=failure)
        result = {"tools": list(tools)}
        if following:
            result["nextCursor"] = following
        return 200, self.reply(request, result)

    @staticmethod
    def reply(request, result):
        return {"jsonrpc": "2.0", "id": request["id"], "result": result}


def start(sample: Sample, *, work: Path) -> Endpoint:
    return Endpoint(sample, work)


def handler_for(endpoint: Endpoint):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def setup(self):
            super().setup()
            with endpoint.lock:
                endpoint.connections += 1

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
                while not endpoint.closed.is_set():
                    try:
                        message = endpoint.outgoing.get(timeout=0.02)
                    except Empty:
                        readable, _, _ = select.select([self.connection], [], [], 0)
                        if readable and not self.connection.recv(1, socket.MSG_PEEK):
                            break
                        continue
                    if message is None:
                        break
                    self.event("message", json.dumps(message))
            except (BrokenPipeError, ConnectionResetError):
                pass
            if not endpoint.closed.is_set():
                endpoint.stream_closed()

        def do_DELETE(self):
            self.rfile.read(int(self.headers.get("Content-Length", 0)))
            status = endpoint.released(self.headers)
            self.send_response(status)
            self.end_headers()

        def do_POST(self):
            protocol = endpoint.sample.protocol
            path = urlsplit(self.path)
            raw = self.rfile.read(int(self.headers["Content-Length"]))
            if protocol == "stdio" and path.path == "/stdio-eof":
                status = endpoint.released(self.headers)
                self.send_response(202 if status == 200 else status)
                self.end_headers()
                return
            if path.path != {"sse": "/inbox", "http": "/mcp", "stdio": "/stdio"}[protocol]:
                self.send_error(404)
                return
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
            if protocol == "http":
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
