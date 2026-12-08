#!/usr/bin/env python3
"""Desk display capability probe.

A throwaway, stdlib-only server for testing what the Lumia 635 (IE11 Mobile,
Windows Phone 8.1) can do, and whether it keeps polling overnight.

  GET  /            probe page (open this on the phone)
  POST /report      capability report from the page (JSON)
  GET  /ping        heartbeat from the page (query string)
  POST /event       one-off events: sound test, visibility, suspend detected
  GET  /beep.wav    generated test tone
  GET  /summary     plain-text summary (open this on the PC)

Data is appended to data/*.jsonl next to this file. Nothing else is touched.
"""
import json
import math
import os
import struct
import time
from datetime import datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "data")
PORT = int(os.environ.get("PROBE_PORT", "8099"))
os.makedirs(DATA, exist_ok=True)


def now_iso():
    return datetime.now().astimezone().isoformat(timespec="seconds")


def append(name, record):
    with open(os.path.join(DATA, name), "a", encoding="utf-8") as f:
        f.write(json.dumps(record) + "\n")


def read_jsonl(name):
    path = os.path.join(DATA, name)
    if not os.path.exists(path):
        return []
    out = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                try:
                    out.append(json.loads(line))
                except ValueError:
                    pass
    return out


def make_wav(freq=880.0, seconds=0.6, rate=22050):
    n = int(seconds * rate)
    frames = bytearray()
    for i in range(n):
        env = min(1.0, i / 500.0, (n - i) / 500.0)
        frames += struct.pack("<h", int(12000 * env * math.sin(2 * math.pi * freq * i / rate)))
    header = b"RIFF" + struct.pack("<I", 36 + len(frames)) + b"WAVE"
    header += b"fmt " + struct.pack("<IHHIIHH", 16, 1, 1, rate, rate * 2, 2, 16)
    header += b"data" + struct.pack("<I", len(frames))
    return header + bytes(frames)


BEEP = make_wav()
with open(os.path.join(HERE, "probe.html"), encoding="utf-8") as f:
    PAGE = f.read().encode("utf-8")
# IE11 Mobile cannot play WAV; beep.mp3 was made with Jellyfin's bundled ffmpeg.
BEEP_MP3 = b""
if os.path.exists(os.path.join(HERE, "beep.mp3")):
    with open(os.path.join(HERE, "beep.mp3"), "rb") as f:
        BEEP_MP3 = f.read()


def fmt_dur(sec):
    sec = int(sec)
    h, rem = divmod(sec, 3600)
    m, s = divmod(rem, 60)
    return "%dh%02dm%02ds" % (h, m, s) if h else "%dm%02ds" % (m, s)


def summary():
    lines = ["Desk display probe summary  (%s)" % now_iso(), ""]
    reports = read_jsonl("reports.jsonl")
    if reports:
        r = reports[-1]
        lines.append("== Latest capability report (%s, from %s)" % (r.get("_received"), r.get("_ip")))
        for k in sorted(r.get("results", {})):
            lines.append("  %-28s %s" % (k, r["results"][k]))
    else:
        lines.append("== No capability report yet. Open the probe page on the phone.")
    lines.append("")

    events = read_jsonl("events.jsonl")
    lines.append("== Events (%d)" % len(events))
    for e in events[-40:]:
        lines.append("  %s  %-14s %s" % (e.get("_received"), e.get("type"), e.get("detail", "")))
    lines.append("")

    pings = read_jsonl("pings.jsonl")
    lines.append("== Heartbeats (%d)" % len(pings))
    if pings:
        ts = [p["_t"] for p in pings]
        first, last = ts[0], ts[-1]
        lines.append("  first        %s" % pings[0]["_received"])
        lines.append("  last         %s  (%s ago)" % (pings[-1]["_received"], fmt_dur(time.time() - last)))
        lines.append("  span         %s" % fmt_dur(last - first))
        gaps = []
        for a, b in zip(pings, pings[1:]):
            g = b["_t"] - a["_t"]
            if g > 45:
                gaps.append((a["_received"], b["_received"], g, b.get("session")))
        lines.append("  gaps > 45s   %d  (expected interval 10s)" % len(gaps))
        for a, b, g, s in gaps[-30:]:
            lines.append("    %s -> %s  %s  session %s" % (a, b, fmt_dur(g), s))
        sessions = []
        for p in pings:
            s = p.get("session")
            if not sessions or sessions[-1][0] != s:
                sessions.append([s, p["_received"], 0])
            sessions[-1][2] += 1
        lines.append("  page loads   %d  (a new session = the page was reloaded)" % len(sessions))
        for s, start, count in sessions[-20:]:
            lines.append("    session %s started %s, %d pings" % (s, start, count))
        p = pings[-1]
        lines.append("  last ping    hidden=%s  timer drift=%sms" % (p.get("hidden"), p.get("drift")))
    return "\n".join(lines) + "\n"


class Handler(BaseHTTPRequestHandler):
    server_version = "probe"

    def log_message(self, fmt, *args):
        pass  # keep the console quiet; everything worth keeping goes to data/

    def send(self, code, body, ctype):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        # IE caches XHR GETs aggressively; forbid it everywhere.
        self.send_header("Cache-Control", "no-store, no-cache, must-revalidate")
        self.send_header("Pragma", "no-cache")
        self.send_header("Expires", "0")
        self.end_headers()
        self.wfile.write(body)

    def meta(self):
        return {
            "_received": now_iso(),
            "_t": time.time(),
            "_ip": self.client_address[0],
            "_ua": self.headers.get("User-Agent", ""),
        }

    def do_GET(self):
        u = urlparse(self.path)
        if u.path in ("/", "/index.html"):
            return self.send(200, PAGE, "text/html; charset=utf-8")
        if u.path == "/beep.wav":
            return self.send(200, BEEP, "audio/wav")
        if u.path == "/beep.mp3":
            return self.send(200, BEEP_MP3, "audio/mpeg")
        if u.path == "/ping":
            q = {k: v[0] for k, v in parse_qs(u.query).items()}
            rec = self.meta()
            rec.update(q)
            append("pings.jsonl", rec)
            # Server time and UTC offset, so the display can show local time
            # whatever time zone the phone itself is set to.
            utc_off = datetime.now().astimezone().utcoffset()
            body = json.dumps({
                "ok": True,
                "server": now_iso(),
                "epochMs": int(time.time() * 1000),
                "utcOffsetMin": int(utc_off.total_seconds() // 60),
            })
            return self.send(200, body.encode(), "application/json")
        if u.path == "/summary":
            return self.send(200, summary().encode("utf-8"), "text/plain; charset=utf-8")
        return self.send(404, b"not found", "text/plain")

    def do_POST(self):
        u = urlparse(self.path)
        length = min(int(self.headers.get("Content-Length") or 0), 256 * 1024)
        raw = self.rfile.read(length)
        try:
            body = json.loads(raw.decode("utf-8") or "{}")
        except ValueError:
            body = {"_unparsed": raw.decode("utf-8", "replace")}
        rec = self.meta()
        if u.path == "/report":
            rec["results"] = body
            append("reports.jsonl", rec)
        elif u.path == "/event":
            rec.update(body)
            append("events.jsonl", rec)
        else:
            return self.send(404, b"not found", "text/plain")
        return self.send(200, b'{"ok":true}', "application/json")


if __name__ == "__main__":
    print("probe listening on :%d, data in %s" % (PORT, DATA), flush=True)
    ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
