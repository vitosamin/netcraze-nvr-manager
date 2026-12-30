#!/usr/bin/env python3
"""Measure NVR recording load with a varying number of enabled cameras.

This is a test-bench helper: it logs in as admin, temporarily disables cameras
above the requested count, samples /api/system/status, and restores the
original enabled flags. Run only against a test instance.
"""

import http.cookiejar
import json
import os
import statistics
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("NVR_BASE", "http://127.0.0.1:18088")
USER = os.environ.get("NVR_USER", "admin")
PASSWORD = os.environ.get("NVR_PW", "")
COUNTS = [int(x) for x in os.environ.get("NVR_COUNTS", "8,4,2").split(",") if x.strip()]
SETTLE = float(os.environ.get("NVR_SETTLE_SEC", "22"))
SAMPLES = int(os.environ.get("NVR_SAMPLES", "8"))
INTERVAL = float(os.environ.get("NVR_INTERVAL_SEC", "5"))

if not PASSWORD:
    sys.exit("set NVR_PW to the admin password")

jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
csrf = ""


def call(path, method="GET", body=None):
    global csrf
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if method not in ("GET", "HEAD"):
        req.add_header("X-CSRF-Token", csrf)
    with opener.open(req, timeout=40) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else None


csrf = call("/api/auth/login", "POST", {"username": USER, "password": PASSWORD})["csrf_token"]
cameras = call("/api/cameras")["cameras"]
original = {c["id"]: c["enabled"] for c in cameras}
ordered = [c for c in cameras if c["enabled"]]
current = dict(original)
results = {}


def set_enabled(cam_id, wanted):
    if current.get(cam_id) != wanted:
        call("/api/cameras/" + cam_id, "PUT", {"enabled": wanted})
        current[cam_id] = wanted


try:
    for count in COUNTS:
        target = {c["id"] for c in ordered[:count]}
        for cam in cameras:
            set_enabled(cam["id"], cam["id"] in target)
        time.sleep(SETTLE)
        samples = []
        for _ in range(SAMPLES):
            time.sleep(INTERVAL)
            status = call("/api/system/status")
            hw = status["hardware"]
            summary = status["summary"]
            samples.append(
                {
                    "cpu_overall": hw["cpu_percent"],
                    "cpu_recorder": hw["recorder_cpu_percent"],
                    "write_bps": hw["recorder_write_bps"],
                    "mem_available": hw["mem_available_bytes"],
                    "recording": summary["recording"],
                    "reconnecting": summary["reconnecting"],
                }
            )

        def avg(key):
            return round(statistics.mean(s[key] for s in samples), 3)

        results[str(count)] = {
            "recording": samples[-1]["recording"],
            "reconnecting": samples[-1]["reconnecting"],
            "cpu_overall_avg_percent": avg("cpu_overall"),
            "cpu_recorder_avg_percent": avg("cpu_recorder"),
            "write_bps_avg": round(statistics.mean(s["write_bps"] for s in samples)),
            "write_mbps_avg": round(statistics.mean(s["write_bps"] for s in samples) / 1e6 * 8, 3),
            "samples": len(samples),
        }
        print(json.dumps({count: results[str(count)]}), flush=True)
finally:
    for cam in cameras:
        try:
            set_enabled(cam["id"], original[cam["id"]])
        except Exception as exc:  # noqa: BLE001 - best effort restore in test helper
            print(f"restore failed for {cam['id']}: {exc}", file=sys.stderr)

print(json.dumps(results, ensure_ascii=False, indent=2))
