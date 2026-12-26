#!/usr/bin/env python3
import http.client
import json
from pathlib import Path
import sys
from urllib.parse import urlsplit


def summary(provider):
    config = (Path.home() / ".config/pluxy-status").read_text().splitlines()
    url, key = config[:2]
    address = urlsplit(url)
    connection = {"https": http.client.HTTPSConnection, "http": http.client.HTTPConnection}
    client = connection[address.scheme](address.netloc, timeout=1)
    try:
        client.request("GET", address.path + "?usage=today", headers={"Authorization": "Bearer " + key})
        response = client.getresponse()
        if response.status != 200:
            return "pluxy HTTP " + str(response.status)
        data = json.loads(response.read(1048576))
    finally:
        client.close()
    if data["version"] != 1:
        return "pluxy · update status line"
    parts = []
    for name in ([provider] if provider else ["claude", "codex"]):
        remaining = [
            100 - max(w["usedPercent"] for w in account["windows"])
            for account in data["accounts"]
            if account.get("provider", "").split("/")[-1] == name
            and account["windows"]
        ]
        if remaining:
            low, high = min(remaining), max(remaining)
            value = f"{low:g}" if low == high else f"{low:g}–{high:g}"
            parts.append(f"{name.title()} {value}% left")
    if not parts:
        parts.append("No quota reading")
    today = data["today"]
    if today["enabled"]:
        parts.append(f'{today["tokens"]:,} tokens today (UTC)')
    return " · ".join(parts)


def line(provider):
    try:
        return summary(provider)
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError):
        return "pluxy unavailable"


URI = "ui://pluxy/quota"
TOOL = {
    "name": "quota",
    "title": "Pluxy quota",
    "description": "Show Codex quota and today's total tokens.",
    "inputSchema": {"type": "object", "properties": {}},
    "annotations": {"readOnlyHint": True},
    "_meta": {"openai/ui": {"entrypoints": [{"type": "statusline", "resourceUri": URI}]}},
}


def respond(method, params):
    if method == "initialize":
        return {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}, "resources": {}},
                "serverInfo": {"name": "pluxy-status", "version": "1"}}
    if method == "ping":
        return {}
    if method == "tools/list":
        return {"tools": [TOOL]}
    if method == "tools/call" and params.get("name") == "quota":
        return {"content": [{"type": "text", "text": line("codex")}]}
    resource = {"uri": URI, "mimeType": "application/json"}
    if method == "resources/list":
        return {"resources": [dict(resource, name="quota")]}
    if method == "resources/templates/list":
        return {"resourceTemplates": []}
    if method == "resources/read" and params.get("uri") == URI:
        tree = {"type": "row", "children": [{"type": "text", "children": [line("codex")]}]}
        return {"contents": [dict(resource, text=json.dumps(tree))]}


def serve():
    for message in sys.stdin:
        request = json.loads(message)
        if "id" not in request:
            continue
        result = respond(request["method"], request.get("params") or {})
        reply = {"jsonrpc": "2.0", "id": request["id"]}
        if result is None:
            reply["error"] = {"code": -32601, "message": "Unknown method or resource"}
        else:
            reply["result"] = result
        print(json.dumps(reply), flush=True)


if __name__ == "__main__":
    if sys.argv[1:] == ["codex"]:
        serve()
    else:
        print(line("claude" if sys.argv[1:] == ["claude"] else None))
