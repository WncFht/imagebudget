# /// script
# requires-python = ">=3.10"
# dependencies = ["websockets==15.0.1"]
# ///
"""Exercise a supplied Codex app-server with local WebSocket responses only."""
import json
import tempfile
import threading
import subprocess
import sys
from pathlib import Path

from websockets.sync.server import serve

import runtime

requests = []
images = []


def answer(ws):
    for raw in ws:
        req = json.loads(raw)
        if req["type"] != "response.create":
            continue
        inp = req.get("input", [])
        if not isinstance(inp, list):
            inp = []
        generated = req.get("generate", True)
        requests.append((generated, bool(req.get("previous_response_id")), len(raw)))
        n = len(requests)
        for x in inp:
            if not isinstance(x.get("output"), list):
                continue
            for part in x["output"]:
                if part.get("type") == "input_image":
                    images.append(part["image_url"])
        response = {"id": f"resp_{n}", "output": []}
        def emit(kind, **fields):
            ws.send(json.dumps(dict(type="response."+kind, **fields)))
        emit("created", response=response)
        if generated:
            if sum(entry[0] for entry in requests) == 1:
                message = dict(type="function_call", name="view_image", call_id="call_1",
                               id="fc_1", arguments=json.dumps(dict(path=str(runtime.home / "probe.png"))))
            else:
                message = dict(type="message", id=f"msg_{n}", role="assistant",
                               content=[dict(type="output_text", text="OK")])
            emit("output_item.done", item=message)
            response["output"].append(message)
        emit("completed", response=dict(response, status="completed"))


if __name__ == "__main__":
    ib, runtime.codex = [str(Path(p).resolve()) for p in sys.argv[1:]]
    with tempfile.TemporaryDirectory() as d, serve(answer, "127.0.0.1", 0, max_size=8<<20) as server:
        threading.Thread(target=server.serve_forever,daemon=True).start()
        runtime.home=Path(d).resolve()
        (runtime.home/"probe.png").write_bytes(runtime.png())
        upstream=f"http://127.0.0.1:{server.socket.getsockname()[1]}/v1"
        proxy=subprocess.Popen([ib,"serve","--websocket","--port","0","--upstream",upstream],
                               stderr=subprocess.PIPE,text=True)
        try:
            local=proxy.stderr.readline().strip().split()[-1]
            assert local.startswith("http://127.0.0.1:")
            runtime.exercise(local,websocket=True)
            assert images and all(x.startswith("data:image/jpeg;") and x==images[0] for x in images)
            assert sum(x[0] for x in requests) == 3
            print("PASS", requests, "images",len(images))
        finally:
            proxy.terminate()
            proxy.wait(timeout=6)
            server.shutdown()
