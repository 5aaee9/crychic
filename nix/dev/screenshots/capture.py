"""Drive one packaged client over nsgo's devtools event stream."""

import http.server
import itertools
import json
import os
import queue
import subprocess
import threading
import time
from pathlib import Path

requests = queue.Queue()
answers = queue.Queue()
ids = itertools.count(1)


class DevTools(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path != "/_nsgo/events?devtools":
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        self.wfile.write(b": connected\n\n")
        while True:
            request = requests.get()
            self.wfile.write(f"data: automation {json.dumps(request)}\n\n".encode())

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.path == "/_nsgo/devtools/out":
            for line in body.splitlines():
                message = json.loads(line)
                if message.get("type") == "automation":
                    answers.put(message["data"])
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"{}")


def call(method, selector, **params):
    ident = next(ids)
    requests.put(
        {"id": ident, "method": method, "params": {"selector": selector, **params}}
    )
    try:
        answer = answers.get(timeout=35)
    except queue.Empty:
        raise TimeoutError(f"{method} {selector}") from None
    if answer["id"] != ident or answer.get("error"):
        raise RuntimeError(f"{method} {selector}: {answer.get('error')}")


def wait(selector, gone=False):
    call("wait", selector, timeout_ms=25000, gone=gone)


def press(selector):
    # wait() returns on the Go graph batch before GTK drains layout; hover settles GTK first.
    call("hover", selector)
    call("press", selector)


def type_text(selector, text, submit=False):
    # Settle GTK layout before focusing/typing into a freshly mounted input.
    call("hover", selector)
    call("type", selector, text=text, submit=submit)


def capture(theme):
    try:
        wait("label:Synced")
    except RuntimeError:
        for title in (
            "Offline",
            "Server problem",
            "Sync problem",
            "Connecting",
            "Catching up",
        ):
            try:
                call("wait", "label:" + title, timeout_ms=200)
            except RuntimeError:
                continue
            raise RuntimeError(title)
        raise
    # The compositor presents the frame after the UI tree changes.
    time.sleep(0.5)
    subprocess.run(["grim", f"/tmp/{theme}.png"], check=True, timeout=10)


def run():
    wait("role:textbox")
    type_text("role:textbox", "http://hs:8008", submit=True)
    wait("text:Username")
    type_text("role:textbox >> nth=0", "alice")
    type_text("role:textbox >> nth=1", "password", submit=True)
    for selector in ("id:recovery-begin", "id:recovery-continue"):
        wait(selector)
        press(selector)
    wait("text:Thanks! I'll try it after lunch.")
    press("text:Crychic")
    wait("text:Count me in!")
    wait("text:Signed in", gone=True)
    capture("light")
    press("id:sidebar-search")
    wait("id:global-search-input")
    # "/" alone enters command mode; the query then leaves one row for Enter.
    type_text("id:global-search-input", "/")
    call("type", "id:global-search-input", text="Switch Appearance", submit=True)
    wait("text:Appearance: Dark")
    wait("text:Appearance: Dark", gone=True)
    capture("dark")


config = Path(os.environ["XDG_CONFIG_HOME"]) / "crychic.moe"
config.mkdir(parents=True, exist_ok=True)
(config / "preferences.json").write_text(
    json.dumps(
        {
            "appearance": "light",
            "language": "en",
            "no_update_checks": True,
            "mono_font_family": "JetBrains Mono",
            "show_members": True,
        }
    )
)
with http.server.ThreadingHTTPServer(("127.0.0.1", 0), DevTools) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    os.environ["NSGO_DEV_SERVER"] = f"http://127.0.0.1:{server.server_port}"
    os.environ["NSGO_DEV_TOKEN"] = "crychic-screenshots"
    with subprocess.Popen(
        ["crychic"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
    ) as app:
        try:
            run()
        finally:
            app.terminate()
            try:
                app.wait(timeout=10)
            except subprocess.TimeoutExpired:
                app.kill()
