"""只调用隔离的测试工具。每个宿主进程创建新会话，保留实际列举、挑战响应或明确拒绝。"""
import json
import os
from http.server import ThreadingHTTPServer
from pathlib import Path
import secrets
import shutil
import subprocess
import threading

from ..fixture import BLUE, digest, require
from ..session import model


def codex(cli, env, challenge, work):
    p = subprocess.Popen([cli, "app-server"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                         stderr=subprocess.DEVNULL, text=True, env=env, cwd=work)
    timeout = threading.Timer(30, p.kill)
    timeout.start()

    def request(index, method, **params):
        msg = dict(method=method, params=params)
        if index:
            msg["id"] = index
        print(json.dumps(msg), file=p.stdin, flush=True)
        if index:
            for line in p.stdout:
                event = json.loads(line)
                if event.get("id") == index:
                    return event
            raise ValueError("Codex 未返回工具事件")

    try:
        request(1, "initialize", clientInfo=dict(name="kitmesh", version="1"), capabilities=dict(experimentalApi=True))
        request(None, "initialized")
        thread = request(2, "thread/start", ephemeral=True, cwd=str(work))["result"]["thread"]["id"]
        inventory = request(3, "mcpServerStatus/list", threadId=thread)["result"]["data"]
        listed = [k for row in inventory if row["name"] == "demo" for k in row["tools"] if k == "echo"]
        reply = request(4, "mcpServer/tool/call", server="demo", tool="echo", arguments=dict(challenge=challenge),
                        threadId=thread)
        event = dict(session=thread, listed=listed)
        if "error" in reply:
            event["denied"] = reply["error"]["message"]
        else:
            event["answer"] = json.loads(reply["result"]["content"][0]["text"])
        return event
    finally:
        timeout.cancel()
        p.stdin.close()
        p.terminate()
        p.wait(timeout=5)


def pi(cli, f, env, token):
    code = """
        const ns = await describeTool("mcp__demo__echo")
        const listed = ns?.match(/mcp__demo__echo/g) || []
        try {
            const result = await tools.mcp__demo__echo({challenge: "%s"})
            return {listed, answer: JSON.parse(result.content[0].text)}
        } catch (err) {
            return {listed, denied: String(err)}
        }""" % token
    offered = []
    with ThreadingHTTPServer(("127.0.0.1", 0), model("codemode", token, offered, dict(code=code))) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        config = dict(baseUrl=f"http://127.0.0.1:{server.server_port}", api="anthropic-messages",
                      apiKey="KITMESH_TEST_KEY", models=[dict(id="fixture")])
        (f.home / ".pi/agent/models.json").write_text(json.dumps(dict(providers=dict(local=config))))
        env.update(KITMESH_TEST_KEY=secrets.token_hex(24), PI_SKIP_VERSION_CHECK="1", PI_OFFLINE="1")
        proc = subprocess.run([cli, "--no-approve", "--no-session", "--mode", "json", "--model", "local/fixture",
                               "--tools", "codemode", "-p", "Call echo"], env=env, cwd=f.work,
                              capture_output=True, text=True, timeout=30)
        server.shutdown()
    events = [json.loads(line) for line in proc.stdout.splitlines()]
    require(proc.returncode == 0 and set(offered) == {1}, "Pi 未提供 codemode")
    result, = [e for e in events if e["type"] == "tool_execution_end" and e["toolName"] == "codemode"
               and e["toolCallId"] == "toolu_"+token and not e["isError"]]
    text, = [b["text"] for b in result["result"]["content"] if '"listed"' in b.get("text", "")]
    event = json.loads(text[text.index("{"):])
    if "answer" in event:
        nested, = [e for e in events if e["type"] == "tool_execution_end" and e["toolName"] == "mcp__demo__echo"
                   and e.get("parentToolCallId") == result["toolCallId"] and not e["isError"]]
        require(json.loads(nested["result"]["content"][0]["text"]) == event["answer"], "Pi 子调用回执不符")
        event["call"] = nested["toolCallId"]
    return dict(session=events[0]["id"], exposure=result["toolName"], **event)


def probe(f, host, expected, reference):
    if host == "antigravity":
        return dict(status="Unknown", reason="缺少已核实的隔离权限和调用事件")
    cli = shutil.which(host)
    if not cli:
        return dict(status="Unknown", reason="未安装宿主")
    env = dict(f.env)
    (f.home / "expect.json").write_text(json.dumps(dict(first=BLUE, key=reference,
                                                        digest=digest(env["TEST_MODE"].encode()))))
    if host == "claude":
        return f.call("demo", BLUE if expected == "active" else expected)
    if host == "pi":
        node = shutil.which("node")
        env["PATH"] = str(Path(node).parent) + os.pathsep + env["PATH"]
    version = subprocess.check_output([cli, "--version"], cwd=f.work, env=env, text=True,
                                      stderr=subprocess.PIPE, timeout=10).strip()
    token = secrets.token_hex(12)
    if host == "pi":
        return f.redact(dict(pi(cli, f, env, token), version=version, challenge=token))
    return f.redact(dict(codex(cli, env, token, f.work), version=version, challenge=token))
