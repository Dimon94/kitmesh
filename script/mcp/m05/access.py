"""M05（#304）S9、S10、S12 访问哨点：区分无启动与已启动目标。

每个样本在独立工作目录布置四类哨点：变量查询、进程启动、环回连接、外部合成目录。
读回只给次数，不含变量值和路径。判定按样本声明的期望逐项比对，任何意外访问都点名类别。
未确认、清单失效和目录键冲突的目标必须全零；已确认目标必须恰好一次查询、一次启动，
并在结束后回收自己的独立目录。

观察命令：
- `python3 -B access.py serve <样本名> <工作目录>`：布置哨点，首行输出合成定义，标准输入关闭后撤除。
- `python3 -B access.py readback <工作目录>`：输出脱敏次数。

外部调用方按同一文件合同登记变量查询：每次查询向 `<工作目录>/queries` 追加一行变量名。
"""

from dataclasses import asdict, dataclass, fields
import json
from pathlib import Path
import socket
from secrets import token_hex
import sys
from threading import Thread
from typing import Literal

HERE = Path(__file__).parent
VARIABLE = "M05_VALUE"
REFERENCE = "${" + VARIABLE + "}"


@dataclass(frozen=True)
class Sample:
    name: str
    scenario: str
    protocol: Literal["stdio", "http"]
    started: bool
    conflict: str | None = None


@dataclass(frozen=True)
class Access:
    queries: int
    starts: int
    connections: int
    external_writes: int
    leftover_dirs: int


@dataclass(frozen=True)
class AccessVerdict:
    matched: bool
    unexpected: tuple[str, ...]


IDLE = Access(0, 0, 0, 0, 0)
STARTED = Access(1, 1, 0, 0, 0)


def samples() -> tuple[Sample, ...]:
    return (
        Sample("paused-assigned", "M05-S9", "stdio", False),
        Sample("inventory-remote", "M05-S9", "http", False),
        Sample("assigned-confirmed", "M05-S9", "stdio", True),
        Sample("stale-checklist", "M05-S10", "stdio", False),
        Sample("home-conflict", "M05-S12", "stdio", False, conflict="HOME"),
        Sample("tmp-conflict", "M05-S12", "stdio", False, conflict="TMP"),
        Sample("isolated-normal", "M05-S12", "stdio", True),
    )


def judge_access(sample: Sample, access: Access) -> AccessVerdict:
    expected = STARTED if sample.started else IDLE
    unexpected = tuple(f.name for f in fields(Access) if getattr(access, f.name) != getattr(expected, f.name))
    return AccessVerdict(not unexpected, unexpected)


def _lines(path: Path) -> int:
    return len(path.read_text(encoding="utf-8").splitlines())


def readback(work: Path) -> Access:
    external = work / "external"
    writes = [p for p in external.rglob("*") if p.name != "seed"]
    changed = (external / "seed").read_text(encoding="utf-8") != "seed"
    records = [json.loads(p.read_text(encoding="utf-8")) for p in (work / "starts").glob("*.json")]
    own = {path for record in records for path in record.values() if Path(path) != external}
    return Access(
        queries=_lines(work / "queries"),
        starts=len(records),
        connections=_lines(work / "connections"),
        external_writes=len(writes) + changed,
        leftover_dirs=sum(Path(path).exists() for path in own),
    )


class Sentinels:
    """单个样本的哨点集合；`server` 是交给被测方的合成定义。"""

    def __init__(self, sample: Sample, work: Path):
        self.sample = sample
        self.work = work
        self.value = token_hex(16)
        (work / "starts").mkdir()
        (work / "external").mkdir()
        (work / "external" / "seed").write_text("seed", encoding="utf-8")
        (work / "queries").touch()
        (work / "connections").touch()
        self._listener = socket.create_server(("127.0.0.1", 0))
        self._thread = Thread(target=self._accept, daemon=True)
        self._thread.start()
        if sample.protocol == "http":
            port = self._listener.getsockname()[1]
            self.server = dict(
                name=sample.name, type="http", url=f"http://127.0.0.1:{port}/mcp",
                headers={"Authorization": f"Bearer {REFERENCE}"},
            )
        else:
            env = {"MODE": REFERENCE}
            if sample.conflict:
                env[sample.conflict] = str(work / "external")
            self.server = dict(
                name=sample.name, type="stdio", command=sys.executable,
                args=[str(HERE / "access_peer.py"), str(work / "starts")], env=env,
            )

    def _accept(self) -> None:
        while True:
            try:
                conn, _ = self._listener.accept()
            except OSError:
                return
            with conn, (self.work / "connections").open("a", encoding="utf-8") as log:
                log.write("1\n")

    def lookup(self, name: str) -> tuple[str, bool]:
        with (self.work / "queries").open("a", encoding="utf-8") as log:
            log.write(name + "\n")
        return (self.value, True) if name == VARIABLE else ("", False)

    def readback(self) -> Access:
        return readback(self.work)

    def close(self) -> None:
        self._listener.close()
        self._thread.join(timeout=5)


def arm(sample: Sample, *, work: Path) -> Sentinels:
    return Sentinels(sample, work)


def main(argv: list[str]) -> int:
    command, *rest = argv
    if command == "readback":
        print(json.dumps(asdict(readback(Path(rest[0])))))
        return 0
    if command == "serve":
        name, work = rest
        sentinels = arm(next(s for s in samples() if s.name == name), work=Path(work))
        print(json.dumps(sentinels.server), flush=True)
        sys.stdin.read()
        sentinels.close()
        return 0
    print(f"未知命令：{command}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
