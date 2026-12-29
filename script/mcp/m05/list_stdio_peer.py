"""M05 列举 stdio 对端：把每行请求转发到环回端点，标准输入关闭时报告释放。"""

from contextlib import closing
import http.client
import json
import os
import sys
from urllib.parse import urlsplit

target = urlsplit(sys.argv[1])


def post(path, body):
    with closing(http.client.HTTPConnection(target.hostname, target.port, timeout=30)) as connection:
        connection.request("POST", path, body, {
            "Authorization": "Bearer " + os.environ["MODE"],
            "X-Peer-Pid": str(os.getpid()),
            "Content-Type": "application/json",
        })
        response = connection.getresponse()
        return response.status, response.read()


for line in sys.stdin:
    status, raw = post(target.path, line)
    if status not in (200, 202):
        sys.exit(3)
    if raw:
        print(json.dumps(json.loads(raw)), flush=True)
post(target.path + "-eof", "{}")
