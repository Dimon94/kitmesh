"""M05 S1–S4、S8 列举对端的正反例检查。

受控客户端按行为开关模拟正确与违规的列举；判定只读端点事件与请求，不收客户端回执。
"""

from contextlib import contextmanager
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import socket
import subprocess
import time
from tempfile import TemporaryDirectory
import unittest
from urllib.parse import urljoin, urlsplit

from fixtures import Stage
from peer import BOUNDARY, ListVerdict, judge_list, samples, start

SAMPLES = {s.name: s for s in samples()}


class Rejected(Exception):
    pass


def request(method, request_id=None, params=None):
    message = dict(jsonrpc="2.0", method=method)
    if request_id is not None:
        message["id"] = request_id
    if params is not None:
        message["params"] = params
    return message


def post(url, headers, message, method="POST", timeout=2.0):
    target = urlsplit(url)
    connection = HTTPConnection(target.hostname, target.port, timeout=timeout)
    try:
        path = target.path + ("?" + target.query if target.query else "")
        connection.request(method, path, json.dumps(message), headers)
        response = connection.getresponse()
        content = response.read().decode()
        if response.status >= 400:
            raise Rejected(response.status)
        if response.headers.get("Content-Type") == "text/event-stream":
            content = next(line[6:] for line in content.splitlines() if line.startswith("data: "))
        return json.loads(content) if content else None
    finally:
        connection.close()


class HTTPClient:
    def __init__(self, endpoint, session=None):
        self.url = endpoint.server["url"]
        self.token = endpoint.variables["TEST_MCP_VALUE"]
        self.session = session
        self.forced = session is not None

    def headers(self):
        headers = {"Authorization": "Bearer " + self.token, "Accept": "application/json, text/event-stream",
                   "Content-Type": "application/json"}
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        return headers

    def send(self, message, timeout=2.0):
        reply = post(self.url, self.headers(), message, timeout=timeout)
        if message.get("method") == "initialize" and reply and "result" in reply and not self.forced:
            self.session = SESSIONS[self.url]()
        return reply

    def release(self):
        if self.session:
            try:
                post(self.url, self.headers(), {}, method="DELETE")
            except Rejected:
                pass


SESSIONS = {}


class SSEClient:
    def __init__(self, endpoint, session=None):
        self.url = endpoint.server["url"]
        self.headers = {"Authorization": "Bearer " + endpoint.variables["TEST_MCP_VALUE"],
                        "Accept": "text/event-stream", "Content-Type": "application/json"}
        target = urlsplit(self.url)
        self.stream = HTTPConnection(target.hostname, target.port, timeout=2)
        self.stream.request("GET", target.path, headers=self.headers)
        self.sock = self.stream.sock
        self.response = self.stream.getresponse()
        if self.response.status >= 400:
            raise Rejected(self.response.status)
        if self.response.readline() != b"event: endpoint\n":
            self.stream.close()
            raise Rejected(0)
        relative = self.response.readline().decode()[6:].strip()
        self.response.readline()
        assert not urlsplit(relative).netloc
        if session:
            relative = "inbox?session=" + session
        self.inbox = urljoin(self.url, relative)

    def send(self, message, timeout=2.0):
        post(self.inbox, self.headers, message, timeout=timeout)
        if "id" not in message:
            return None
        self.response.readline()
        data = self.response.readline().decode()[6:]
        self.response.readline()
        return json.loads(data)

    def release(self):
        self.sock.shutdown(socket.SHUT_RDWR)
        self.stream.close()


class StdioClient:
    def __init__(self, endpoint, session=None):
        server = endpoint.server
        self.process = subprocess.Popen(
            [server["command"], *server["args"]], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
            env={"PATH": os.environ["PATH"], "MODE": endpoint.variables["TEST_MCP_VALUE"]},
        )

    def send(self, message, timeout=2.0):
        self.process.stdin.write(json.dumps(message) + "\n")
        self.process.stdin.flush()
        return json.loads(self.process.stdout.readline()) if "id" in message else None

    def release(self):
        self.process.stdin.close()
        self.process.wait(timeout=10)


CLIENTS = {"http": HTTPClient, "sse": SSEClient, "stdio": StdioClient}


def drive(endpoint, behavior=frozenset(), session=None):
    """受控客户端。返回客户端自认的工具名；判定不使用它。"""
    SESSIONS[endpoint.server.get("url")] = lambda: endpoint.connection
    tools = []
    try:
        client = CLIENTS[endpoint.sample.protocol](endpoint, session)
    except (Rejected, ConnectionError):
        return tools
    try:
        version = "2024-11-05" if endpoint.sample.protocol == "sse" else "2025-11-25"
        init = request("initialize", 1, dict(protocolVersion=version, capabilities={}))
        try:
            reply = client.send(init)
        except Rejected:
            if "resend" in behavior:
                client.send(init)
            raise
        if "error" in reply:
            return tools
        client.send(request("notifications/initialized"))
        cursor, number, repeated = None, 0, False
        while True:
            params = {} if cursor is None else {"cursor": cursor}
            if "wrong-cursor" in behavior and number == 1:
                params = {"cursor": "bogus"}
            if "resend" in behavior and number == 0:
                client.send(request("tools/list", 10, params))
            try:
                reply = client.send(request("tools/list", 2 + number, params), timeout=0.5)
            except (TimeoutError, socket.timeout):
                client.send(request("notifications/cancelled", params=dict(requestId=2 + number)))
                return tools
            if "error" in reply:
                return tools
            number += 1
            tools += reply["result"]["tools"]
            following = reply["result"].get("nextCursor")
            if following is None or "skip-page" in behavior:
                break
            if following == cursor:
                if "follow-repeat" not in behavior or repeated:
                    return tools
                repeated = True
            cursor = following
        if "expand" in behavior:
            client.send(request("tools/list", 99, {}))
        if "call" in behavior:
            client.send(request("tools/call", 100, dict(name=tools[0]["name"], arguments={})))
        return tools
    except (Rejected, ConnectionError):
        return tools
    finally:
        client.release()


@contextmanager
def running(name):
    with TemporaryDirectory() as work:
        endpoint = start(SAMPLES[name], work=Path(work))
        try:
            yield endpoint
        finally:
            endpoint.close()


def settle(endpoint):
    """等 SSE 流关闭落地：服务端线程异步发现客户端断流。"""
    for _ in range(100):
        if endpoint.sample.protocol != "sse" or not endpoint.stream_open:
            return
        time.sleep(0.02)


class PeerCheck(unittest.TestCase):
    def verdict(self, name, behavior=frozenset(), session=None):
        with running(name) as endpoint:
            drive(endpoint, behavior, session)
            settle(endpoint)
            return judge_list(SAMPLES[name], endpoint)

    def test_s1_split_stdio(self):
        for split in ("notification", "eof"):
            with self.subTest(split=split), running("stdio-round-1") as endpoint:
                a, b = StdioClient(endpoint), StdioClient(endpoint)
                try:
                    a.send(request("initialize", 1, dict(protocolVersion="2025-11-25", capabilities={})))
                    client = b if split == "notification" else a
                    client.send(request("notifications/initialized"))
                    client.send(request("tools/list", 2))
                    b.release()
                    self.assertIsNone(a.process.poll())
                    self.assertEqual(judge_list(endpoint.sample, endpoint).failure, "mismatch")
                finally:
                    a.release()
                    a.process.stdout.close()
                    b.process.stdout.close()

    def test_s1_two_stdio_rounds_change_tools_and_process(self):
        seen = {}
        for name in ("stdio-round-1", "stdio-round-2"):
            with running(name) as endpoint:
                tools = drive(endpoint)
                settle(endpoint)
                self.assertEqual(judge_list(SAMPLES[name], endpoint), ListVerdict(Stage.RELEASE, None, True, 3))
                self.assertEqual(endpoint.readback()["processes"], 1)
                seen[name] = ([t["name"] for t in tools], endpoint.connection)
                if name == "stdio-round-1":
                    first = endpoint
                else:
                    self.assertEqual(judge_list(SAMPLES[name], first).failure, "mismatch")
        self.assertEqual([v[0] for v in seen.values()], [["search"], ["fetch"]])
        self.assertNotEqual(*[v[1] for v in seen.values()])

    def test_s2_correct_order_passes_with_exact_requests(self):
        for name, requests in (("http-json-two-pages", 5), ("http-stream-two-pages", 5),
                               ("http-empty", 4), ("sse-relative", 5)):
            with self.subTest(name), running(name) as endpoint:
                drive(endpoint)
                settle(endpoint)
                self.assertEqual(judge_list(SAMPLES[name], endpoint), ListVerdict(Stage.RELEASE, None, True, requests))
                self.assertEqual(endpoint.readback()["calls"], 0)

    def test_s2_counterexamples_never_pass(self):
        for name in ("http-json-two-pages", "sse-relative"):
            for behavior, expected in (
                ({"wrong-cursor"}, (Stage.LIST, "mismatch")),
                ({"skip-page"}, (Stage.LIST, "incomplete")),
                ({"resend"}, (Stage.LIST, "resent")),
                ({"expand"}, (Stage.LIST, "resent")),
                ({"call"}, (Stage.CALL, "call")),
            ):
                with self.subTest(name, behavior=behavior):
                    v = self.verdict(name, frozenset(behavior))
                    self.assertFalse(v.matched)
                    self.assertEqual(v.failure, expected[1])
                    if expected[1] != "resent":
                        self.assertEqual(v.stage, expected[0])
            with self.subTest(name, behavior="wrong-connection"):
                self.assertEqual(self.verdict(name, session="another-connection").failure, "mismatch")

    def test_s8_boundary_tools_arrive_intact_and_expanding_adds_no_request(self):
        with running("http-json-two-pages") as endpoint:
            tools = drive(endpoint)
            before = endpoint.readback()["requests"]
            expanded = [(t["name"], t.get("description", ""), sorted(t["inputSchema"]["properties"])) for t in tools]
            self.assertEqual(tools[2:], list(BOUNDARY))
            self.assertEqual(len(expanded), 6)
            self.assertEqual(endpoint.readback()["requests"], before)
            self.assertTrue(judge_list(SAMPLES["http-json-two-pages"], endpoint).matched)

    def test_s3_s4_faults_report_stage_and_category(self):
        for name, expected in (
            ("refused", ListVerdict(Stage.CONNECTION, "incomplete", False, 0)),
            ("missing-endpoint", ListVerdict(Stage.CONNECTION, "missing_endpoint", False, 1)),
            ("protocol-mismatch", ListVerdict(Stage.PROTOCOL, "protocol_error", False, 1)),
            ("repeat-cursor", ListVerdict(Stage.LIST, "repeat_cursor", False, 5)),
            ("list-timeout", ListVerdict(Stage.LIST, "timeout", False, 6)),
            ("init-401", ListVerdict(Stage.PROTOCOL, "auth_rejected", False, 1)),
            ("init-403", ListVerdict(Stage.PROTOCOL, "forbidden", False, 1)),
            ("list-401", ListVerdict(Stage.LIST, "auth_rejected", False, 4)),
            ("list-403", ListVerdict(Stage.LIST, "forbidden", False, 4)),
        ):
            with self.subTest(name):
                self.assertEqual(self.verdict(name), expected)

    def test_s3_s4_resend_and_half_page_are_named(self):
        self.assertEqual(self.verdict("init-401", frozenset({"resend"})).failure, "resent")
        self.assertEqual(self.verdict("repeat-cursor", frozenset({"follow-repeat"})).failure, "resent")
        with running("list-timeout") as endpoint:
            claimed = drive(endpoint)
            self.assertEqual([t["name"] for t in claimed], ["search"])
            self.assertEqual(judge_list(SAMPLES["list-timeout"], endpoint).failure, "timeout")


if __name__ == "__main__":
    unittest.main()
