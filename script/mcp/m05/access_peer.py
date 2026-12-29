"""M05 受控 stdio 对端：启动即登记，并向自身 HOME 与临时目录键写探针。

参数为登记目录。任一目录键指向外部合成目录时，探针落进外部目录，由读回识别。
"""

import json
import os
from pathlib import Path
import sys

KEYS = ("HOME", "TMP", "TEMP", "TMPDIR")

starts = Path(sys.argv[1])
dirs = {key: os.environ[key] for key in KEYS if key in os.environ}
(starts / f"{os.getpid()}.json").write_text(json.dumps(dirs), encoding="utf-8")
for path in dirs.values():
    (Path(path) / ".m05-probe").write_text("probe", encoding="utf-8")
sys.stdin.read()
