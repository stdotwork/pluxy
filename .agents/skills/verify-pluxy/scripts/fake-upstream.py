#!/usr/bin/env -S python3 -I
"""An OpenAI-compatible provider that fails on demand.

usage: fake-upstream.py <state folder> [port]

It writes its port to <state folder>/port and one line per request to <state folder>/upstream.log.
Files in the state folder decide its replies, and are read again for each request:

  models          the model IDs it lists, one per line (default: fake-gpt)
  refuse-<key>    refuses that key: 401 invalid_api_key
  broke-<key>     refuses that key: 402 insufficient_balance
  mode            one of the names below: every reply fails with secrets in its error text

A request with max_tokens over 100000 is refused with a 400.
"""
import base64
import json
import secrets
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

if len(sys.argv) < 2:
    sys.exit(__doc__)
state = Path(sys.argv[1])
port = int(sys.argv[2]) if len(sys.argv) > 2 else 0


def token_part(value):
    return base64.urlsafe_b64encode(value).rstrip(b"=").decode()


made_up_jwt = ".".join([token_part(b'{"alg":"HS256"}'), token_part(b'{"sub":"echo-test"}'), token_part(secrets.token_bytes(32))])
made_up_key = "sk-" + "proj-" + secrets.token_hex(16)

ECHOES = {
    "echo-key": (401, "invalid_api_key", "Incorrect API key provided: {key}."),
    "echo-masked": (401, "invalid_api_key", "Incorrect API key provided: {masked}."),
    "echo-bearer": (401, "token_expired", "Token expired. Request had Authorization: Bearer {jwt} (key {key})"),
    "echo-quota": (429, "insufficient_quota", "Quota exceeded for key={key}; retry with token {jwt}"),
    "echo-other": (403, "forbidden", "Project key {other} has no access; session {jwt}"),
    "echo-text": (401, None, "upstream gateway: invalid api_key={key} (Authorization: Bearer {jwt})"),
    "expired": (401, "token_expired", "The token has expired. Please sign in again."),
}


def file_text(name, default=""):
    path = state / name
    return path.read_text().strip() if path.exists() else default


class Upstream(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, status, body, content_type):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def send_json(self, status, value):
        self.send(status, json.dumps(value).encode(), "application/json")

    def send_error_reply(self, status, code, message, **extra):
        self.send_json(status, {"error": {"message": message, "type": "invalid_request_error", "code": code, **extra}})

    def do_GET(self):
        if not self.path.endswith("/models"):
            return self.send_error_reply(404, "not_found", "not found")
        models = file_text("models", "fake-gpt").split()
        self.send_json(200, {"object": "list", "data": [{"id": m, "object": "model"} for m in models]})

    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0"))) or b"{}")
        key = self.headers.get("Authorization", "").removeprefix("Bearer ").strip()
        mode = file_text("mode")
        with (state / "upstream.log").open("a") as log:
            log.write(f"{self.path} key=...{key[-4:]} mode={mode or 'ok'} max_tokens={request.get('max_tokens')}\n")
        if (state / f"refuse-{key}").exists():
            return self.send_error_reply(401, "invalid_api_key", "Authentication failed for this key")
        if (state / f"broke-{key}").exists():
            return self.send_error_reply(402, "insufficient_balance", "Insufficient balance: top up your account to continue")
        if mode in ECHOES:
            status, code, text = ECHOES[mode]
            message = text.format(key=key, masked=f"{key[:7]}****{key[-4:]}", jwt=made_up_jwt, other=made_up_key)
            if code is None:
                return self.send(status, message.encode(), "text/plain")
            return self.send_error_reply(status, code, message)
        if (request.get("max_tokens") or 0) > 100000:
            return self.send_error_reply(400, "invalid_value", "max_tokens is too large", param="max_tokens")
        self.reply(request, f"ok from {key[-4:]}")

    def reply(self, request, text):
        head = {"id": "c1", "created": 1, "model": request.get("model")}
        usage = {"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5}
        message = {"role": "assistant", "content": text}
        if not request.get("stream"):
            choice = {"index": 0, "message": message, "finish_reason": "stop"}
            return self.send_json(200, {**head, "object": "chat.completion", "choices": [choice], "usage": usage})
        chunks = [
            {"choices": [{"index": 0, "delta": message, "finish_reason": None}]},
            {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}], "usage": usage},
        ]
        lines = [json.dumps({**head, "object": "chat.completion.chunk", **c}) for c in chunks] + ["[DONE]"]
        self.send(200, "".join(f"data: {line}\n\n" for line in lines).encode(), "text/event-stream")


server = ThreadingHTTPServer(("127.0.0.1", port), Upstream)
(state / "port").write_text(str(server.server_address[1]))
server.serve_forever()
