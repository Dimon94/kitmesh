from contextlib import contextmanager
from dataclasses import asdict, replace
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
from urllib.parse import urljoin, urlsplit
import unittest

from contract import Event, Failure, Fault, Stage, judge, judge_receipt, samples, start


@contextmanager
def running(case):
    with TemporaryDirectory() as work:
        endpoint = start(case, work=Path(work))
        try:
            yield endpoint, Path(work)
        finally:
            endpoint.close()


def request(method, request_id=None, params=None):
    message = dict(jsonrpc="2.0", method=method)
    if request_id is not None:
        message["id"] = request_id
    if params is not None:
        message["params"] = params
    return message


def http_headers(case):
    return {
        "Authorization": "Bearer " + case.variables["TEST_MCP_VALUE"],
        "Accept": "application/json, text/event-stream",
        "Content-Type": "application/json",
    }


def post(url, headers, message, timeout=2):
    target = urlsplit(url)
    connection = HTTPConnection(target.hostname, target.port, timeout=timeout)
    try:
        path = target.path + ("?" + target.query if target.query else "")
        connection.request("POST", path, json.dumps(message), headers)
        response = connection.getresponse()
        content = response.read().decode()
        if response.status >= 400:
            return response.status, response.headers, None
        if response.headers.get("Content-Type") == "text/event-stream":
            content = next(line[6:] for line in content.splitlines() if line.startswith("data: "))
        return response.status, response.headers, json.loads(content) if content else None
    finally:
        connection.close()


def initialize(call, version="2025-11-25"):
    return call(request("initialize", 1, dict(protocolVersion=version, capabilities={})))


def receipt(case, endpoint, reply):
    result = reply["result"]
    return Event(
        Stage.RESULT, case.protocol, case.round_id, endpoint.connection,
        call_id=json.dumps(reply["id"]), challenge=result.get("structuredContent", {}).get("challenge", ""),
        failure=Failure.TOOL if result.get("isError") else None,
    )


class ContractCheck(unittest.TestCase):
    def test_samples_and_start_signature(self):
        cases = samples()
        self.assertEqual(
            [(case.scenario, case.protocol, case.http_response) for case in cases],
            [("S2", "http", "json"), ("S2", "http", "event-stream"), ("S3", "sse", None), ("S7", "stdio", None)],
        )
        self.assertEqual(len({case.challenge for case in cases}), len(cases))
        self.assertEqual(len({case.round_id for case in cases}), len(cases))
        self.assertEqual(cases[-1].server["args"], ["blue sky", ""])
        for case in cases:
            with self.subTest(protocol=case.protocol):
                self.assertEqual(case.server["type"], case.protocol)
                self.assertIn("${TEST_MCP_VALUE}", json.dumps(case.server))
                with running(case) as (endpoint, _):
                    self.assertFalse(judge_receipt(case, endpoint, None).matched)

    def test_receipt_requires_list_call_and_current_round(self):
        for case in samples():
            with self.subTest(protocol=case.protocol, response=case.http_response):
                connection = "synthetic-connection"
                call_id = "synthetic-call"
                run, connected, protocol, listed, called, result = (
                    Event(stage, case.protocol, case.round_id, connection) for stage in Stage
                )
                listed = replace(listed, tools=(case.tool,))
                called = replace(called, tool=case.tool, call_id=call_id, challenge=case.challenge)
                result = replace(result, call_id=call_id, challenge=case.challenge)
                prefix = (run, connected, protocol)
                complete = (*prefix, listed, called, result)
                for label, events, stage, failure in (
                    ("只读回配置", (), Stage.RUN, Failure.INCOMPLETE),
                    ("认证被拒绝", (run, replace(connected, failure=Failure.AUTH_REJECTED)), Stage.CONNECTION, Failure.AUTH_REJECTED),
                    ("只完成握手", prefix, Stage.LIST, Failure.INCOMPLETE),
                    ("未列举", (*prefix, called, result), Stage.LIST, Failure.INCOMPLETE),
                    ("重复列举目标", (*prefix, replace(listed, tools=(case.tool, case.tool)), called, result), Stage.LIST, Failure.MISMATCH),
                    ("未调用", (*prefix, listed), Stage.CALL, Failure.INCOMPLETE),
                    ("无回执", complete[:-1], Stage.RESULT, Failure.INCOMPLETE),
                    ("错挑战", (*complete[:-1], replace(result, challenge="wrong")), Stage.RESULT, Failure.MISMATCH),
                    ("旧回执", (*complete[:-1], replace(result, round_id="previous")), Stage.RESULT, Failure.MISMATCH),
                    ("错连接", (*complete[:-1], replace(result, connection="previous")), Stage.RESULT, Failure.MISMATCH),
                    ("错调用", (*complete[:-1], replace(result, call_id="previous")), Stage.RESULT, Failure.MISMATCH),
                    ("工具失败", (*complete[:-1], replace(result, failure=Failure.TOOL)), Stage.RESULT, Failure.TOOL),
                ):
                    with self.subTest(label=label):
                        verdict = judge(case, connection, events)
                        self.assertFalse(verdict.matched)
                        self.assertEqual((verdict.stage, verdict.failure), (stage, failure))
                verdict = judge(case, connection, complete)
                self.assertTrue(verdict.matched)
                self.assertEqual(asdict(verdict), dict(
                    protocol=case.protocol, stage=Stage.RESULT, matched=True, count=6, failure=None,
                ))

    def http_round(self, case, endpoint):
        url = endpoint.server["url"]
        headers = http_headers(case)
        send = lambda message: post(url, headers, message)
        status, response_headers, reply = initialize(send)
        self.assertEqual(status, 200)
        self.assertEqual(reply["result"]["protocolVersion"], "2025-11-25")
        self.assertEqual(response_headers["Content-Type"], {
            "json": "application/json", "event-stream": "text/event-stream",
        }[case.http_response])
        headers.update({"Mcp-Session-Id": response_headers["Mcp-Session-Id"], "Mcp-Protocol-Version": "2025-11-25"})
        self.assertEqual(send(request("notifications/initialized"))[::2], (202, None))
        return send, headers

    def test_s2_http_rounds_require_real_client_receipts(self):
        previous = None
        previous_session = None
        for case in samples()[:2]:
            with self.subTest(format=case.http_response), running(case) as (endpoint, _):
                send, headers = self.http_round(case, endpoint)
                if previous_session is not None:
                    stale = dict(headers, **{"Mcp-Session-Id": previous_session})
                    self.assertEqual(post(endpoint.server["url"], stale, request("tools/list", 2))[0], 404)
                previous_session = headers["Mcp-Session-Id"]
                self.assertFalse(judge_receipt(case, endpoint, None).matched)
                status, _, result = send(request("tools/list", 2))
                self.assertEqual(status, 200)
                self.assertEqual([tool["name"] for tool in result["result"]["tools"]], [case.tool])
                _, _, reply = send(request("tools/call", 3, dict(name=case.tool, arguments={"challenge": case.challenge})))
                seen = receipt(case, endpoint, reply)
                self.assertTrue(judge_receipt(case, endpoint, seen).matched)
                self.assertFalse(judge_receipt(case, endpoint, None).matched)
                if previous is not None:
                    self.assertFalse(judge_receipt(case, endpoint, previous).matched)
                previous = seen
                self.assertEqual(set(asdict(judge_receipt(case, endpoint, seen))), {"protocol", "stage", "matched", "count", "failure"})

        case = samples()[0]
        with running(case) as (endpoint, _):
            send, _ = self.http_round(case, endpoint)
            self.assertEqual(send(request("tools/call", 2, dict(name=case.tool, arguments={"challenge": case.challenge})))[0], 400)
            self.assertEqual(judge_receipt(case, endpoint, None).stage, Stage.LIST)

    def test_s3_legacy_sse_delivers_on_original_stream(self):
        case = samples()[2]
        with running(case) as (endpoint, _):
            url = endpoint.server["url"]
            target = urlsplit(url)
            stream = HTTPConnection(target.hostname, target.port, timeout=2)
            try:
                stream.request("GET", target.path, headers=http_headers(case))
                response = stream.getresponse()
                self.assertEqual(response.readline(), b"event: endpoint\n")
                relative = response.readline().decode().removeprefix("data: ").strip()
                self.assertFalse(urlsplit(relative).netloc)
                self.assertEqual(response.readline(), b"\n")

                def send(message):
                    self.assertEqual(post(urljoin(url, relative), http_headers(case), message)[::2], (202, None))
                    if "id" not in message:
                        return None
                    self.assertEqual(response.readline(), b"event: message\n")
                    reply = json.loads(response.readline().decode().removeprefix("data: "))
                    self.assertEqual(response.readline(), b"\n")
                    return reply

                self.assertEqual(initialize(send, "2024-11-05")["result"]["protocolVersion"], "2024-11-05")
                send(request("notifications/initialized"))
                self.assertEqual([x["name"] for x in send(request("tools/list", 2))["result"]["tools"]], [case.tool])
                result = send(request("tools/call", 3, dict(name=case.tool, arguments={"challenge": case.challenge})))
                seen = receipt(case, endpoint, result)
                self.assertTrue(judge_receipt(case, endpoint, seen).matched)
                self.assertFalse(judge_receipt(case, endpoint, replace(seen, connection="another-stream")).matched)
            finally:
                stream.close()

    def test_s7_stdio_and_failure_stages(self):
        stdio = samples()[-1]
        with running(stdio) as (endpoint, work):
            server = endpoint.server
            self.assertEqual(server["args"][-2:], ["blue sky", ""])
            messages = (
                request("initialize", 1, dict(protocolVersion="2025-11-25", capabilities={})),
                request("notifications/initialized"),
                request("tools/list", 2),
                request("tools/call", 3, dict(name=stdio.tool, arguments={"challenge": stdio.challenge})),
            )
            env = {"PATH": os.defpath, "HOME": str(work), "XDG_CONFIG_HOME": str(work), "MODE": stdio.variables["TEST_MCP_VALUE"]}
            if os.name == "nt":
                env["SystemRoot"] = os.environ["SystemRoot"]
            result = subprocess.run([server["command"], *server["args"]], cwd=work, env=env,
                                    input="".join(json.dumps(m) + "\n" for m in messages),
                                    text=True, capture_output=True, timeout=5)
            self.assertEqual(result.returncode, 0, "隔离子进程未成功读取并返回三条回执")
            listed = json.loads(result.stdout.splitlines()[1])
            self.assertEqual([x["name"] for x in listed["result"]["tools"]], [stdio.tool])
            self.assertTrue(judge_receipt(stdio, endpoint, receipt(stdio, endpoint, json.loads(result.stdout.splitlines()[2]))).matched)

        http, _, sse, _ = samples()
        with running(http) as (endpoint, _):
            send_bad = lambda message: post(endpoint.server["url"], http_headers(http) | {"Authorization": "Bearer wrong"}, message)
            self.assertEqual(initialize(send_bad)[0], 401)
            verdict = judge_receipt(http, endpoint, None)
            self.assertEqual((verdict.stage, verdict.failure), (Stage.CONNECTION, Failure.AUTH_REJECTED))
        sse = replace(sse, fault=Fault.MISSING_ENDPOINT)
        with running(sse) as (endpoint, _):
            target = urlsplit(endpoint.server["url"])
            connection = HTTPConnection(target.hostname, target.port, timeout=2)
            try:
                connection.request("GET", target.path, headers=http_headers(sse))
                self.assertNotIn(b"event: endpoint", connection.getresponse().read())
                self.assertEqual(judge_receipt(sse, endpoint, None).failure, Failure.MISSING_ENDPOINT)
            finally:
                connection.close()
        for fault, failure in ((Fault.TOOL_ERROR, Failure.TOOL), (Fault.WRONG_CHALLENGE, Failure.MISMATCH), (Fault.TIMEOUT, Failure.TIMEOUT)):
            case = replace(samples()[0], fault=fault)
            with self.subTest(fault=fault), running(case) as (endpoint, _):
                send, headers = self.http_round(case, endpoint)
                self.assertEqual(send(request("tools/list", 2))[0], 200)
                message = request("tools/call", 3, dict(name=case.tool, arguments={"challenge": case.challenge}))
                if fault == Fault.TIMEOUT:
                    with self.assertRaises(TimeoutError):
                        post(endpoint.server["url"], headers, message, timeout=0.2)
                    seen = None
                else:
                    seen = receipt(case, endpoint, send(message)[2])
                verdict = judge_receipt(case, endpoint, seen)
                self.assertFalse(verdict.matched)
                self.assertEqual((verdict.stage, verdict.failure), (Stage.RESULT, failure))


if __name__ == "__main__":
    unittest.main(verbosity=2)
