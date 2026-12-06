#!/usr/bin/env python3
"""Deterministic Codex App Server JSONL subset used by Go tests and smoke fixtures."""
from __future__ import annotations

import json
import os
import sys


def send(value: dict) -> None:
    sys.stdout.write(json.dumps(value, separators=(",", ":")) + "\n")
    sys.stdout.flush()


hanging_turns = set()

for line in sys.stdin:
    request = json.loads(line)
    method = request.get("method", "")
    request_id = request.get("id")
    params = request.get("params") or {}
    if request_id is None:
        continue
    if method == "initialize":
        send({"id": request_id, "result": {"userAgent": "mock-codex/1"}})
    elif method == "model/list":
        # codex ≥0.151 wire shape: models under "data".
        send({"id": request_id, "result": {"data": [{"id": "gpt-test"}, {"id": "fail-start"}]}})
    elif method == "account/rateLimits/read":
        if os.environ.get("MOCK_CODEX_USAGE_ERROR"):
            send({"id": request_id, "error": {"code": -32603, "message": os.environ["MOCK_CODEX_USAGE_ERROR"]}})
            continue
        used_percent = 5
        count_path = os.environ.get("MOCK_CODEX_USAGE_COUNT")
        if count_path:
            try:
                with open(count_path, encoding="utf-8") as count_file:
                    calls = int(count_file.read() or "0")
            except FileNotFoundError:
                calls = 0
            calls += 1
            with open(count_path, "w", encoding="utf-8") as count_file:
                count_file.write(str(calls))
            used_percent += calls - 1
        snapshot = {
            "limitId": "codex",
            "planType": "plus",
            "primary": {"usedPercent": used_percent, "windowDurationMins": 300, "resetsAt": 1794854971},
            "secondary": {"usedPercent": 25, "windowDurationMins": 10080, "resetsAt": 1795173670},
        }
        send({"id": request_id, "result": {"rateLimits": snapshot, "rateLimitsByLimitId": {"codex": snapshot}}})
    elif method == "thread/start":
        if params.get("model") == "fail-start":
            send({"id": request_id, "error": {"code": -32000, "message": "mock start failure"}})
        else:
            send({"id": request_id, "result": {"thread": {"id": "mock-thread"}}})
    elif method == "thread/resume":
        send({"id": request_id, "result": {"thread": {"id": params["threadId"]}}})
    elif method == "turn/start":
        send({"id": request_id, "result": {"turn": {"id": "mock-turn", "status": "inProgress"}}})
        thread_id = params["threadId"]
        prompt = " ".join(item.get("text", "") for item in params.get("input", []))
        if "mock turn error" in prompt:
            send({"method": "turn/completed", "params": {"threadId": thread_id, "turn": {"id": "mock-turn", "status": "failed"}}})
            continue
        if "mock hang" in prompt:
            # Stays in progress until turn/interrupt, like a long real turn.
            hanging_turns.add((thread_id, "mock-turn"))
            continue
        send({"method": "item/reasoning/summaryTextDelta", "params": {"threadId": thread_id, "turnId": "mock-turn", "itemId": "reason-1", "delta": "thinking"}})
        send({"method": "item/agentMessage/delta", "params": {"threadId": thread_id, "turnId": "mock-turn", "itemId": "answer-1", "delta": "mock answer"}})
        send({"method": "item/commandExecution/outputDelta", "params": {"threadId": thread_id, "turnId": "mock-turn", "itemId": "command-1", "delta": "command output"}})
        send({"method": "turn/diff/updated", "params": {"threadId": thread_id, "turnId": "mock-turn", "diff": "diff --git a/a b/a"}})
        send({"method": "thread/tokenUsage/updated", "params": {"threadId": thread_id, "tokenUsage": {"last": {"totalTokens": 10}, "modelContextWindow": 1000}}})
        send({"method": "turn/completed", "params": {"threadId": thread_id, "turn": {"id": "mock-turn", "status": "completed"}}})
    elif method == "turn/interrupt":
        # Current codex app-server requires turnId next to threadId.
        if "turnId" not in params:
            send({"id": request_id, "error": {"code": -32600, "message": "Invalid request: missing field `turnId`"}})
            continue
        send({"id": request_id, "result": {}})
        key = (params.get("threadId", ""), params["turnId"])
        if key in hanging_turns:
            hanging_turns.discard(key)
            send({"method": "turn/completed", "params": {"threadId": key[0], "turn": {"id": key[1], "status": "interrupted"}}})
    else:
        send({"id": request_id, "error": {"code": -32601, "message": method}})
