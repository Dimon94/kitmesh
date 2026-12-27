"""旁录原版 --activity 已有的协议往返，不插入事件或额外查询。"""

import json
from pathlib import Path
import sys
import time

sys.path.insert(0, str(Path.cwd() / "script"))
import verify_desktop


class Trace:
    def __init__(self, stream):
        self.stream = stream
        self.previous = None
        self.start = time.monotonic()

    def log(self, kind, data):
        print("S15", round(time.monotonic() - self.start, 4), kind, json.dumps(data, ensure_ascii=False))

    def write(self, data):
        request = json.loads(data)
        self.method = request["method"]
        if self.method in ("act", "input"):
            self.previous = None
            self.log("请求", request)
        return self.stream.write(data)

    def readline(self):
        data = self.stream.readline()
        if self.method in ("act", "input"):
            self.log("回执", json.loads(data))
        elif self.method == "tree":
            tree = json.loads(data).get("result", {})
            nodes = tree.get("nodes", [])
            state = dict(window=tree.get("window"), focus=tree.get("focus"),
                         focused=[n for n in nodes if n["id"] == tree.get("focus")],
                         menu=[n for n in nodes if n["role"].startswith("menu")])
            if state != self.previous:
                self.log("焦点与菜单", state)
                self.previous = state
        return data


original = verify_desktop.exercise


def trace(stream, *args):
    return original(Trace(stream), *args)


verify_desktop.exercise = trace
assert sys.argv[3:] == ["--activity"]
verify_desktop.main()
