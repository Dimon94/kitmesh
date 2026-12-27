"""只在临时个人目录中连接合成端点。原始请求、响应与变量值不进入旅程记录。"""
from contextlib import closing
from dataclasses import asdict, replace
import json
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory

from ..fixture import Fixture, require, unique
from ..session import session
from .contract import Fault, Stage, judge_receipt, samples, start


def cases(scenario):
    http, stream, legacy, local = samples()
    if scenario == "S2":
        return [("json", http), ("event-stream", stream)]
    if scenario == "S3":
        return [("sse", legacy)]
    return [
        ("missing_variable", http), ("authentication", samples()[0]),
        ("missing_endpoint", replace(legacy, fault=Fault.MISSING_ENDPOINT)),
        ("tool_error", replace(samples()[0], fault=Fault.TOOL_ERROR)),
        ("timeout", replace(samples()[0], fault=Fault.TIMEOUT)),
        ("mismatch", replace(samples()[0], fault=Fault.WRONG_CHALLENGE)),
        ("corrected", stream), ("stdio", local),
    ]


def local_endpoint(sample, work):
    if sample.protocol == "stdio":
        shutil.copyfile(Path(__file__).with_name("stdio_peer.py"), work / "stdio_peer.py")
    endpoint = start(sample, work=work)
    if sample.protocol == "stdio":
        endpoint.server["args"][2] = "stdio_peer.py"
    return closing(endpoint)


def definition(endpoint, case):
    return dict(endpoint.server, notes="只读\n文档", timeout=1000 if case == "timeout" else 15000)


def go(f, request, env):
    proc = subprocess.run([f.probe], cwd=f.work, env=env, input=json.dumps(request),
                          capture_output=True, text=True, timeout=25)
    require(proc.returncode == 0, f"Go 读回与调用探针退出 {proc.returncode}")
    if proc.stdout:
        return json.loads(proc.stdout)


def call(f, case, endpoint, client, sessions):
    sample = endpoint.sample
    doc = json.loads(f.host.read_bytes(), object_pairs_hook=unique)
    expected = definition(endpoint, case)
    del expected["name"], expected["notes"]
    require(doc["mcpServers"].get("echo") == expected, "Claude Code 个人入口与合成配置不符")
    env = dict(f.env, **sample.variables, CLAUDE_CODE_TMPDIR=str(f.home))
    if case == "missing_variable":
        env.pop("TEST_MCP_VALUE")
    if case == "authentication":
        env["TEST_MCP_VALUE"] = "rejected"
    if client == "go":
        result = go(f, dict(Challenge=sample.challenge), env)
        version = "Go"
        listed = result["Listed"]
        answer = result["Challenge"]
        stage, failure = result["Stage"], result["Failure"]
    else:
        cli = shutil.which("claude")
        if not cli:
            return dict(status="Unknown", reason="缺少隔离 Claude Code")
        result = session(cli, f.work, env, "echo", "", challenge=sample.challenge)
        version = result["version"]
        listed = len(result["tools"])
        answer = result["answer"].get("challenge")
        require(result["exit"] == 0 and result["session"] and result["session"] not in sessions and result["offered"] and
                set(result["offered"]) == {listed}, "Claude Code 新会话工具曝光不符")
        sessions.add(result["session"])
        if answer:
            require(result["servers"] == ["connected"] and result["uses"] == ["toolu_"+sample.challenge]
                    and result["results"] == 1 and result["errors"] == 0, "Claude Code 缺少对应调用回执")
        stage, failure = "", ""
    events = endpoint.events()
    received = None
    if answer and events[-1].stage == Stage.RESULT:
        received = replace(events[-1], challenge=answer)
    verdict = judge_receipt(sample, endpoint, received)
    return dict(version=version, listed=listed, calls=endpoint.calls, received=bool(answer), stage=stage, failure=failure,
                verdict=asdict(verdict))


def check(case, client, value):
    v = value["verdict"]
    protocol = {"sse": "sse", "missing_endpoint": "sse", "stdio": "stdio"}.get(case, "http")
    require(v["protocol"] == protocol and value["version"], "协议或客户端版本不符")
    expected = {"missing_variable": ("lookup", "missing_variable", 1),
                "authentication": ("initialize", "authentication", 2),
                "missing_endpoint": ("connect", "missing_endpoint", 2),
                "tool_error": ("call", "tool_error", 6),
                "timeout": ("call", "timeout", 6)}
    if case in expected:
        stage, failure, count = expected[case]
        if client == "claude" and case in ("missing_variable", "authentication"):
            require(v["failure"] == "auth_rejected" and v["count"] in (2, 3), "Claude Code 未被隔离端点拒绝")
            count = v["count"]
        elif case != "missing_variable":
            require(v["failure"] == ("auth_rejected" if case == "authentication" else failure), "端点失败类型不符")
        require(value["calls"] == int(stage == "call") and not v["matched"] and not value["received"] and v["count"] == count and
                value["listed"] == int(stage == "call"), "失败阶段或请求次数不符")
        if client == "go":
            require((value["stage"], value["failure"]) == (stage, failure), "Go 未返回预期阶段与类别")
        return
    require(value["calls"] == value["listed"] == 1 and value["received"] and v["stage"] == "result" and v["count"] == 6,
            "缺少本次连接中的列举或实际工具结果")
    require(v["matched"] if case != "mismatch" else v["failure"] == "mismatch", "挑战判定不符")


def isolated(probe, scenario, client):
    sessions = set()
    for case, sample in cases(scenario):
        with TemporaryDirectory() as tmp:
            f = Fixture(Path(tmp).resolve() / "home", None)
            f.probe = probe
            with local_endpoint(sample, f.work) as endpoint:
                go(f, dict(Seed=definition(endpoint, case)), f.env)
                require(len(endpoint.events()) == 1, "保存时访问了端点")
                value = call(f, case, endpoint, client, sessions)
                print(json.dumps(dict(case=case, client=client, **value)), flush=True)
                require(value.get("status") != "Unknown", "未取得独立会话证据")
                check(case, client, value)
