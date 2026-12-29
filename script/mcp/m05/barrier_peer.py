"""M05 屏障对端：一个受控 stdio 目标，三类资源各由一个独立后代持有、各等一道屏障。

用法：`barrier_peer.py peer <端口> <工作目录> <ID> <pass|fail>`。
对端进程建独立目录，再派生三个脱离会话的后代：
`stream` 向观察端开一条流，`dir` 负责删目录，`child` 只是延迟退出的后代。
握手与分页各等一道屏障；收到停止（标准输入关闭）后对端立即退出，
三个后代分别等 `stream`、`dir`、`child` 屏障才放手，模拟延迟后代、迟关的流和迟删的目录。
"""

import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
from threading import Event, Thread
import time


def gate(work, item, name, stop=None):
    path = work / "gates" / f"{item}.{name}"
    while not path.exists():
        if stop is not None and stop.is_set():
            return False
        time.sleep(0.005)
    return True


def stopping(work, item):
    while not (work / "stopping" / item).exists():
        time.sleep(0.005)


def publish(path, text):
    staged = path.with_name(f".{path.name}")
    staged.write_text(text)
    staged.rename(path)


def child(work, item):
    publish(work / "children" / item, str(os.getpid()))
    stopping(work, item)
    gate(work, item, "child")


def stream(work, item, port):
    connection = socket.create_connection(("127.0.0.1", port))
    connection.sendall(f"hello {item}\n".encode())
    publish(work / "streams" / item, "")
    stopping(work, item)
    gate(work, item, "stream")
    connection.close()


def remove(work, item):
    stopping(work, item)
    gate(work, item, "dir")
    shutil.rmtree(work / "dirs" / item)


def peer(port, work, item, outcome):
    (work / "dirs" / item).mkdir()
    for role in ("child", "stream", "dir"):
        subprocess.Popen([sys.executable, "-I", "-B", __file__, role, str(port), str(work), item],
                         stdin=subprocess.DEVNULL, start_new_session=True)
    while not ((work / "children" / item).exists() and (work / "streams" / item).exists()):
        time.sleep(0.005)
    stop = Event()
    Thread(target=lambda: (sys.stdin.read(), stop.set()), daemon=True).start()
    if gate(work, item, "handshake", stop):
        if outcome == "fail":
            print(json.dumps({"phase": "failed"}), flush=True)
        elif gate(work, item, "page", stop):
            print(json.dumps({"phase": "listed"}), flush=True)
    stop.wait()
    (work / "stopping" / item).touch()


if __name__ == "__main__":
    role, port, work, item = sys.argv[1], int(sys.argv[2]), Path(sys.argv[3]), sys.argv[4]
    if role == "peer":
        peer(port, work, item, sys.argv[5])
    elif role == "child":
        child(work, item)
    elif role == "stream":
        stream(work, item, port)
    else:
        remove(work, item)
