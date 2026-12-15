# /// script
# requires-python = ">=3.12"
# dependencies = ["numpy==2.5.5", "pillow==13.0.0", "websockets==15.0.1"]
# ///
"""Loopback bench. Never reads Codex config or sends prompts to a model."""

import argparse
import base64
import http.client
import http.server
import io
import json
import platform
import re
import subprocess
import threading
import time
from contextlib import contextmanager
from pathlib import Path

import numpy as np
from PIL import Image
from websockets.sync.client import connect
from websockets.sync.server import serve

WIDTH, HEIGHT = 1280, 720


def preview(seed):
    """Synthetic skyline with shared-channel grain and a seeded building layout."""
    rng = np.random.default_rng(seed)
    y, x = np.mgrid[:HEIGHT, :WIDTH].astype(np.float32)
    ramp = 1.0 - y / HEIGHT
    sky = np.stack([209 - 138 * ramp, 182 - 63 * ramp, 160 + 13 * ramp], axis=-1)
    for layer in range(3):
        left = -int(rng.integers(20, 80))
        while left < WIDTH:
            right = left + int(rng.integers(45, 142))
            top = int(rng.integers(110, 385)) + 120 * layer
            window = ((x[top:, max(0, left) : right] - left) % 14 < 8) & (
                y[top:, max(0, left) : right] % 21 < 11
            )
            wall = np.array([107, 128, 145]) - 36 * layer
            sky[top:, max(0, left) : right] = wall + window[:, :, None] * [23, 24, 26]
            left = right + int(rng.integers(2, 24))
    sky += rng.normal(0, 5, (HEIGHT, WIDTH, 1)).astype(np.float32)
    return Image.fromarray(np.clip(sky, 0, 255).astype(np.uint8))


def encode(im, fmt="PNG"):
    buf = io.BytesIO()
    im.save(buf, format=fmt)
    return (
        "data:image/"
        + fmt.lower()
        + ";base64,"
        + base64.b64encode(buf.getvalue()).decode()
    )


def decode(url):
    return Image.open(io.BytesIO(base64.b64decode(url.split(",", 1)[1])))


def tool(i, url, detail="high"):
    return {
        "type": "custom_tool_call_output",
        "call_id": f"call_{i}",
        "output": [{"type": "input_image", "detail": detail, "image_url": url}],
    }


def body(items, turn=None):
    req = {"model": "bench", "input": items}
    if turn is not None:
        req["type"] = "response.create"
        if turn > 0:
            req["previous_response_id"] = f"resp_{turn}"
    return json.dumps(req, separators=(",", ":")).encode()


def get_images(data):
    return [
        part["image_url"]
        for item in json.loads(data)["input"]
        for part in item.get("output", [])
        if part.get("type") == "input_image"
    ]


def push(conn, data):
    """Feed a fresh connection or a reused one. Response body is a byte count."""
    start = time.perf_counter_ns()
    conn.request("POST", "/v1/responses", data, {"Content-Type": "application/json"})
    r = conn.getresponse()
    assert r.status == 200, r.status
    n = int(r.read())
    return n, (time.perf_counter_ns() - start) / 1e6


def counters(conn):
    conn.request("GET", "/healthz")
    response = conn.getresponse()
    response.read()
    assert response.status == 204
    return {
        k: int(v)
        for k, v in re.findall(r"(\w+)=(\d+)", response.headers["ImageBudget-Stats"])
    }


def connection(port):
    return http.client.HTTPConnection("127.0.0.1", port, timeout=30)


class Receiver(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        data = self.rfile.read(int(self.headers["Content-Length"]))
        if self.server.capture:
            self.server.latest = data
        size = str(len(data)).encode()
        del data
        self.send_response(200)
        self.send_header("Content-Length", str(len(size)))
        self.end_headers()
        self.wfile.write(size)


@contextmanager
def gateway(binary, port, ws=False):
    args = [binary, "serve", "--port", "0", "--upstream", f"http://127.0.0.1:{port}/v1"]
    if ws:
        args.append("--websocket")
    # Consume the ready line, then drain logs to keep the pipe from filling.
    p = subprocess.Popen(args, stderr=subprocess.PIPE, text=True)
    drainer = threading.Thread(target=p.stderr.read, daemon=True)
    try:
        ready = p.stderr.readline()
        assert ready.startswith("ready http://127.0.0.1:"), ready
        drainer.start()
        yield int(ready.split(":")[-1].split("/")[0])
    finally:
        p.terminate()
        p.wait(timeout=10)
        if drainer.is_alive():
            drainer.join(timeout=2)
        p.stderr.close()


def sequence():
    for i in range(8):
        yield [
            {
                "type": "custom_tool_call",
                "name": "view_image",
                "call_id": f"call_{i}",
                "input": "{}",
            },
            tool(i, encode(preview(i))),
        ]
    yield [{"role": "user", "content": "Compare the eight previews."}]


def http_replay(server, proxy, images):
    direct = connection(server.server_port)
    server.capture = True
    items = []
    prev = []
    original, optimized, psnr = [], [], []
    for i, delta in enumerate(images):
        items.extend(delta)
        data = body(items)
        original.append(push(direct, data)[0])
        assert server.latest == data
        optimized.append(push(proxy, data)[0])
        result = get_images(server.latest)
        assert len(result) == min(i + 1, 8)
        if i:
            assert result[: len(prev)] == prev
        prev = result
        assert json.loads(server.latest) == json.loads(
            body(
                [
                    tool(j // 2, result[j // 2])
                    if item.get("type") == "custom_tool_call_output"
                    else item
                    for j, item in enumerate(items)
                ]
            )
        )
    for i, url in enumerate(prev):
        before, after = preview(i), decode(url)
        assert before.size == after.size
        mse = np.mean(
            (np.asarray(before, dtype=float) - np.asarray(after, dtype=float)) ** 2
        )
        psnr.append(round(float(10 * np.log10(255**2 / mse)), 3) if mse else None)
    direct.close()
    stats = counters(proxy)
    assert stats["requests"] == 9 and stats["local_hits"] == 36
    return {
        "direct": original,
        "optimized": optimized,
        "psnr_db": psnr,
        "local_hits": stats["local_hits"],
    }, prev


def ws_replay(binary, images, expected):
    rows = {}
    requests = []

    def receive(ws):
        for raw in ws:
            requests.append(raw.encode())
            ws.send(
                json.dumps(
                    {
                        "type": "response.completed",
                        "response": {"id": f"resp_{len(requests)}"},
                    }
                )
            )

    def run(port, label):
        requests.clear()
        with connect(
            f"ws://127.0.0.1:{port}/v1/responses", compression=None, proxy=None
        ) as ws:
            for i, delta in enumerate(images):
                msg = body(delta, i)
                ws.send(msg.decode())
                assert (
                    json.loads(ws.recv(timeout=20))["response"]["id"] == f"resp_{i + 1}"
                )
                target = list(delta)
                if label == "optimized" and i < 8:
                    target[-1] = tool(i, expected[i])
                assert requests[-1] == body(target, i)
        rows[label] = [len(b) for b in requests]

    with serve(receive, "127.0.0.1", 0, max_size=96 << 20, compression=None) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        port = server.socket.getsockname()[1]
        try:
            run(port, "direct")
            with gateway(binary, port, ws=True) as local:
                run(local, "optimized")
        finally:
            server.shutdown()
    return rows


def controls(server, proxy):
    im = preview(60)
    png = encode(im)
    alpha = im.convert("RGBA")
    alpha.putalpha(128)
    color = Image.fromarray(
        np.random.default_rng(80).integers(0, 256, (480, 640, 3), dtype=np.uint8)
    )
    controls = {
        "original": tool(0, png, "original"),
        "jpeg": tool(0, encode(im, "JPEG")),
        "alpha": tool(0, encode(alpha)),
        "color noise": tool(0, encode(color)),
        "user": {
            "role": "user",
            "content": [{"type": "input_image", "image_url": png}],
        },
    }
    for sample in controls.values():
        data = body([sample])
        push(proxy, data)
        assert server.latest == data
    server.capture = False
    server.latest = None
    return list(controls)


def timing(server, proxy):
    direct = connection(server.server_port)
    tiny = body([{"role": "user", "content": "hello"}])
    records = {
        k: []
        for k in [
            "text_direct",
            "text_proxy",
            "image_direct",
            "image_cold",
            "image_warm",
        ]
    }
    for i in range(520):
        for route in (
            ["text_proxy", "text_direct"] if i % 2 else ["text_direct", "text_proxy"]
        ):
            _, ms = push(proxy if route == "text_proxy" else direct, tiny)
            if i >= 20:
                records[route].append(round(ms, 5))
    initial = counters(proxy)
    for i in range(30):
        data = body([tool(i, encode(preview(100 + i)))])
        for k in ["image_direct", "image_cold", "image_warm"]:
            n, ms = push(direct if k == "image_direct" else proxy, data)
            if k != "image_direct":
                assert n < len(data)
            records[k].append(round(ms, 5))
    final = counters(proxy)
    assert final["local_hits"] - initial["local_hits"] == 30
    assert final["rewrites"] - initial["rewrites"] == 60
    direct.close()
    return records


def main():
    if not __debug__:
        raise SystemExit("Run without -O so benchmark assertions stay enabled")
    parser = argparse.ArgumentParser()
    parser.add_argument("--ws-bin", type=Path, help="experimental WebSocket build")
    parser.add_argument("--out", type=Path, default=Path("bin/run.json"))
    args = parser.parse_args()
    result = {
        "os": platform.system(),
        "architecture": platform.machine(),
        "go": subprocess.check_output(["go", "version"], text=True).strip(),
        "version": subprocess.check_output(
            ["bin/imagebudget", "version"], text=True
        ).strip(),
        "seed_range": [0, 7],
        "dimensions": [WIDTH, HEIGHT],
    }
    images = list(sequence())
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Receiver) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with gateway("bin/imagebudget", server.server_port) as port:
                proxy = connection(port)
                result["http"], expected = http_replay(server, proxy, images)
                result["unchanged"] = controls(server, proxy)
                result["ms"] = timing(server, proxy)
                proxy.close()
        finally:
            server.shutdown()
    if args.ws_bin:
        result["ws"] = ws_replay(str(args.ws_bin.resolve()), images, expected)
        result["ws_version"] = subprocess.check_output(
            [args.ws_bin.resolve(), "version"], text=True
        ).strip()
    for mode in ("http", "ws"):
        if mode in result:
            print(mode, result[mode])
    for label, samples in result["ms"].items():
        print(label, len(samples), np.percentile(samples, [50, 95]))
    args.out.write_text(json.dumps(result, indent=2, allow_nan=False) + "\n")


if __name__ == "__main__":
    main()
