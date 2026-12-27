#!/usr/bin/env python3
# Copyright (C) 2026 ThingsPanel contributors
# SPDX-License-Identifier: GPL-3.0-only
"""Independent standard-library camera-cloud event simulator; demo credentials only."""
import argparse
import base64
import gzip
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import time
from urllib.parse import parse_qs, urlsplit

SECURITY = "MDEyMzQ1Njc4OWFiY2RlZg=="
PATH = "/common/app/get/eventlist"


def rc4(key, data):
    state = list(range(256))
    j = 0
    for i in range(256):
        j = (j + state[i] + key[i % len(key)]) % 256
        state[i], state[j] = state[j], state[i]
    i = j = 0
    out = bytearray()
    for pos in range(1024 + len(data)):
        i = (i + 1) % 256
        j = (j + state[i]) % 256
        state[i], state[j] = state[j], state[i]
        k = state[(state[i] + state[j]) % 256]
        if pos >= 1024:
            out.append(data[pos - 1024] ^ k)
    return bytes(out)


def sign(key, params):
    parts = ["GET", PATH]
    parts += [k + "=" + params[k] for k in sorted(params)]
    parts.append(base64.b64encode(key).decode())
    return base64.b64encode(hashlib.sha1("&".join(parts).encode()).digest()).decode()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass  # Request targets contain session material; never log them.

    def reply(self, status, body):
        self.send_response(status)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        try:
            parsed = urlsplit(self.path)
            if parsed.path != PATH:
                self.reply(404, b"not found")
                return
            params = parse_qs(parsed.query, strict_parsing=True)
            if set(params) != {"data", "rc4_hash__", "signature", "ssecurity", "_nonce"} or any(len(v) != 1 for v in params.values()):
                raise ValueError("query")
            params = {k: v[0] for k, v in params.items()}
            if params["ssecurity"] != SECURITY:
                raise ValueError("security")
            nonce = base64.b64decode(params["_nonce"], validate=True)
            if len(nonce) != 12 or abs(int.from_bytes(nonce[8:], "big") - int(time.time() / 60)) > 2:
                raise ValueError("nonce")
            key = hashlib.sha256(base64.b64decode(SECURITY) + nonce).digest()
            enc = {k: params[k] for k in ("data", "rc4_hash__")}
            if not hmac.compare_digest(sign(key, enc), params["signature"]):
                raise ValueError("signature")
            plain = {k: rc4(key, base64.b64decode(v, validate=True)).decode() for k, v in enc.items()}
            if not hmac.compare_digest(sign(key, {"data": plain["data"]}), plain["rc4_hash__"]):
                raise ValueError("inner signature")
            cookies = dict(item.strip().split("=", 1) for item in self.headers.get("Cookie", "").split(";") if "=" in item)
            wanted = {"userId": "demo-user", "cUserId": "demo-cuser", "serviceToken": "demo-token", "yetAnotherServiceToken": "demo-token", "PassportDeviceId": "demo-device", "countryCode": "CN", "locale": "zh_CN", "channel": "MI_APP_STORE"}
            if cookies != wanted or self.headers.get("User-Agent") != "authorized-session-test" or self.headers.get("miot-encrypt-algorithm") != "ENCRYPT-RC4":
                raise ValueError("session")
            data = json.loads(plain["data"])
            fixed = {"did": "123456789", "model": "chuangmi.camera.ipc019", "doorBell": "false", "eventType": "Default", "needMerge": "true", "sortType": "DESC", "region": "CN", "language": "zh_CN", "limit": "50"}
            if set(data) != set(fixed) | {"beginTime", "endTime"} or any(data[k] != v for k, v in fixed.items()):
                raise ValueError("event query")
            begin, cursor = int(data["beginTime"]), int(data["endTime"])
            end = begin + 300000
            if abs(end - int(time.time() * 1000)) > 10000 or cursor not in (end, end - 6000):
                raise ValueError("window or cursor")
        except (ValueError, KeyError, TypeError, UnicodeError):
            self.reply(401, b'{"code":4,"message":"invalid demo session or request"}')
            return
        if self.server.mode == "unauthorized":
            self.reply(401, b'{"code":4}')
            return
        if self.server.mode == "malformed":
            self.reply(200, b'{"code":0,"data":{}}')
            return
        if self.server.mode == "empty":
            body = {"events": [], "isContinue": False}
        elif cursor == end:
            body = {"thirdPartPlayUnits": [{"fileId": "newest", "createTime": end - 5000, "eventType": "Motion", "duration": 6.5, "isAlarm": True}], "isContinue": True, "nextTime": end - 6000}
        else:
            body = {"thirdPartPlayUnits": [{"fileId": "older", "createTime": end - 10000, "eventType": "Motion", "duration": "12", "isAlarm": False}], "isContinue": False}
        plain = json.dumps({"code": 0, "data": body}, separators=(",", ":")).encode()
        self.reply(200, base64.b64encode(rc4(key, gzip.compress(plain))))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8080)
    parser.add_argument("--mode", choices=("normal", "empty", "unauthorized", "malformed"), default="normal")
    args = parser.parse_args()
    server = ThreadingHTTPServer(("0.0.0.0", args.port), Handler)
    server.mode = args.mode
    print("sim-mijia-camera-cloud listening on 0.0.0.0:%s (%s)" % (args.port, args.mode), flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
