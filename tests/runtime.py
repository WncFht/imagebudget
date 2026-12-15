"""Exercise the app-server of a supplied Codex binary against a local fixture.
Usage: python3 tests/runtime.py ./bin/imagebudget /absolute/path/to/codex
"""
import hashlib
import http.server
import json
import os
from pathlib import Path
import random
import struct
import subprocess
import sys
import tempfile
import threading
import zlib


def png():
    rng = random.Random(10)
    def chunk(tag, data):
        return (struct.pack(">I", len(data)) + tag + data
                + struct.pack(">I", zlib.crc32(tag + data)))
    rows = b"".join(b"\x00" + b"".join(bytes([v])*3 for v in rng.randbytes(800))
                    for _ in range(600))
    return (b"\x89PNG\r\n\x1a\n"
            + chunk(b"IHDR", struct.pack(">IIBBBBB", 800, 600, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b""))


class Mock(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        assert self.path == "/v1/responses"
        body = self.rfile.read(int(self.headers["Content-Length"]))
        req = json.loads(body)
        n = len(records)+1
        images = [p["image_url"] for x in req["input"]
                  if isinstance(x.get("output"), list)
                  for p in x["output"] if p.get("type") == "input_image"]
        records.append((len(body), [(v[0:21], hashlib.sha256(v.encode()).hexdigest()) for v in images]))
        msg = dict(type="message", id=f"msg_{n}", role="assistant",
                   content=[dict(type="output_text", text="OK")])
        if n == 1:
            msg = dict(type="function_call", name="view_image", call_id="call_1", id="fc_1",
                       arguments=json.dumps(dict(path=str(home / "probe.png"))))
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for kind, value in [
            ("created", dict(response=dict(id=f"resp_{n}"))),
            ("output_item.done", dict(item=msg)),
            ("completed", dict(response=dict(id=f"resp_{n}", status="completed", output=[msg]))),
        ]:
            self.wfile.write(("data: "+json.dumps(dict(type="response."+kind, **value))+"\n\n").encode())


def exercise(url, websocket=False):
    (home / "config.toml").write_text(f'''model_provider = "local"
model = "gpt-5.4"
[model_providers.local]
name = "local"
base_url = "{url}"
wire_api = "responses"
supports_websockets = {str(websocket).lower()}
stream_max_retries = 0
request_max_retries = 0
''')
    env = dict(HOME=str(home), CODEX_HOME=str(home), PATH=os.environ["PATH"],
               USER=os.environ.get("USER","tester"), RUST_LOG="error")
    p = subprocess.Popen([codex, "app-server"], env=env, cwd=home, stdin=-1, stdout=-1,
                         stderr=subprocess.DEVNULL, text=True)
    timer = threading.Timer(50, p.kill)
    timer.start()

    def read():
        line = p.stdout.readline()
        assert line, "app-server stopped or timed out"
        event = json.loads(line)
        assert "error" not in event and event.get("method") != "error"
        return event

    def rpc(method, params, index):
        message = dict(method=method, params=params)
        if index:
            message["id"] = index
        print(json.dumps(message), file=p.stdin, flush=True)
        while index:
            j = read()
            if j.get("id") == index:
                return j["result"]

    try:
        rpc("initialize", dict(clientInfo=dict(name="local_probe", version="1.0")), 1)
        rpc("initialized", {}, 0)
        t = rpc("thread/start", dict(ephemeral=True, cwd=str(home)), 2)
        for i in range(2):
            rpc("turn/start", dict(threadId=t["thread"]["id"],
                                  input=[dict(type="text",text="test",text_elements=[])]), 3+i)
            while True:
                j = read()
                if j.get("method") == "turn/completed":
                    assert j["params"]["turn"]["status"] == "completed"
                    break
    finally:
        timer.cancel()
        p.terminate()
        p.wait(timeout=5)


if __name__ == "__main__":
    ib, codex = [str(Path(p).resolve()) for p in sys.argv[1:]]
    mock = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Mock)
    threading.Thread(target=mock.serve_forever, daemon=True).start()
    upstream = f"http://127.0.0.1:{mock.server_port}/v1"
    with tempfile.TemporaryDirectory() as d:
        home = Path(d).resolve()
        (home / "probe.png").write_bytes(png())
        proxy = subprocess.Popen([ib, "serve", "--port", "0", "--upstream", upstream],
                                 stderr=subprocess.PIPE, text=True)
        try:
            local = proxy.stderr.readline().strip().split()[-1]
            assert local.startswith("http://127.0.0.1:")
            records = []
            exercise(local)
            assert len(records) == 3 and len(records[1][1]) == 1
            assert records[1][1] == records[2][1], "tool image replay drift"
            assert records[1][1][0][0].startswith("data:image/jpeg")
            print("PASS", [n for n,_ in records], "stable replay")
        finally:
            proxy.terminate()
            proxy.wait(timeout=6)
