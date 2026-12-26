from contextlib import closing
import http.client
import json
import os
from pathlib import Path
import sys
from urllib.parse import urlsplit


origin, expected_work, *arguments = sys.argv[1:]
target = urlsplit(origin)
if target.hostname != "127.0.0.1" or arguments != ["blue sky", ""] or Path.cwd() != Path(expected_work):
    sys.exit(2)

for line in sys.stdin:
    with closing(http.client.HTTPConnection(target.hostname, target.port, timeout=5)) as connection:
        connection.request("POST", target.path, line, {
            "Authorization": "Bearer " + os.environ["MODE"],
            "X-Args-Match": "yes",
            "Content-Type": "application/json",
        })
        response = connection.getresponse()
        raw = response.read()
        if response.status not in (200, 202):
            sys.exit(3)
        if raw:
            print(json.dumps(json.loads(raw)), flush=True)
