"""Isolated integration test. Uses real user supervision, a synthetic config and a loopback-only upstream."""
import http.server
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import threading
import urllib.request

binary = Path(sys.argv[1]).resolve()
class Mock(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass
    def do_POST(self):
        assert self.path == "/v1/responses"
        req = self.rfile.read(int(self.headers["Content-Length"]))
        self.send_response(200)
        self.end_headers()
        self.wfile.write(req)

mock = http.server.ThreadingHTTPServer(("127.0.0.1",0),Mock)
threading.Thread(target=mock.serve_forever,daemon=True).start()
with socket.socket() as probe:
    probe.bind(("127.0.0.1",0))
    port=probe.getsockname()[1]
with tempfile.TemporaryDirectory(dir=Path.cwd()) as tmp:
    home=Path(tmp)
    conf=home/".codex/config.toml"
    conf.parent.mkdir()
    env=dict(os.environ,HOME=tmp,CODEX_HOME=str(conf.parent))
    base=f"http://127.0.0.1:{mock.server_port}/v1"
    conf.write_text(f"""model_provider = "local-probe"
[model_providers.local-probe]
name = "local"
wire_api = "responses"
base_url = '{base}' # preserve
""")
    before=conf.read_bytes()
    def cli(*args,ok=True):
        x=subprocess.run([binary,*args],env=env,capture_output=True,text=True,timeout=55)
        print(*args,x.returncode,x.stdout.strip(),x.stderr.strip(),flush=True)
        if (x.returncode==0)!=ok: raise RuntimeError(args)
    external="--external" in sys.argv
    proc=None
    try:
        if external:
            proc=subprocess.Popen([binary,"serve","--upstream",base,"--port",str(port)],stderr=subprocess.PIPE,text=True)
            assert "ready" in proc.stderr.readline()
        opts=["--external"] if external else []
        cli("install","--dry-run","--port",str(port),*opts)
        assert conf.read_bytes()==before
        cli("install","--port",str(port),*opts)
        cli("doctor")
        assert f"127.0.0.1:{port}" in conf.read_text()
        data=json.dumps({"input":"local probe"}).encode()
        with urllib.request.urlopen(f"http://127.0.0.1:{port}/v1/responses",data,timeout=4) as r:
            assert r.read()==data
        cli("status")
        if not external:
            cli("update",ok=False)
        cli("disable")
        assert conf.read_bytes()==before
        if not external:
            cli("update")
        cli("enable")
        cli("doctor")
        cli("uninstall")
        assert conf.read_bytes()==before
        assert not (home/".local/share/imagebudget/state.json").exists()
        print("PASS: exact config restoration")
    finally:
        if (home/".local/share/imagebudget/state.json").exists():
            cli("uninstall")
        if proc:
            proc.terminate()
            proc.wait(timeout=5)
