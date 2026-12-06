#!/usr/bin/env python3
"""Deterministic ACP NDJSON agent used by the Go chat test suites."""

from __future__ import annotations

import json
import os
import sys
import threading
import time
import uuid
from typing import Any


write_lock = threading.Lock()
cancelled: set[str] = set()


def send(value: dict[str, Any]) -> None:
    with write_lock:
        sys.stdout.write(json.dumps(value, separators=(",", ":")) + "\n")
        sys.stdout.flush()


def response(request_id: Any, result: Any = None, error: dict[str, Any] | None = None) -> None:
    frame: dict[str, Any] = {"jsonrpc": "2.0", "id": request_id}
    frame["error" if error else "result"] = error if error else result
    send(frame)


def update(session_id: str, text: str) -> None:
    send(
        {
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": session_id,
                "update": {
                    "sessionUpdate": "agent_message_chunk",
                    "content": {"type": "text", "text": text},
                },
            },
        }
    )


def tool_update(session_id: str) -> None:
    send(
        {
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": session_id,
                "update": {
                    "sessionUpdate": "tool_call",
                    "toolCallId": "mock-read",
                    "title": "Read fixture",
                    "status": "completed",
                    "arguments": {"path": "fixture.txt"},
                },
            },
        }
    )


usage_totals: dict[str, int] = {}


def run_prompt(request_id: Any, params: dict[str, Any]) -> None:
    session_id = str(params.get("sessionId", ""))
    blocks = params.get("prompt") or []
    text = "".join(str(block.get("text", "")) for block in blocks if isinstance(block, dict))
    if prompt_log := os.environ.get("MOCK_PROMPT_LOG"):
        with write_lock:
            with open(prompt_log, "a", encoding="utf-8") as stream:
                stream.write(json.dumps({"session_id": session_id, "text": text}) + "\n")
    tool_update(session_id)
    if "MOCK_DELAY" in text:
        time.sleep(0.5)
    if "MOCK_END_TASK_DECISION" in text:
        update(session_id, "工作已完成。\n<viewer-decision>\nversion: 1\nkind: choice\nquestion: What should happen next?\noption: Continue checking\noption: End current task\noption_action: end_current_task\ndisplay: buttons\ntone: neutral\n</viewer-decision>")
    elif "MOCK_NO_DECISION" in text:
        update(session_id, "本轮工作已完成，没有额外选项。")
    elif "MOCK_DECISION" in text:
        update(session_id, "请选择后续方向：\n<viewer-decision>\nversion: 1\nkind: choice\nquestion: Continue with the recommended path?\noption: Recommended path\noption: Alternative path\ndisplay: buttons\ntone: neutral\n</viewer-decision>")
    else:
        update(session_id, "mock: ")
        update(session_id, text)
    if "long" in text.lower():
        deadline = time.monotonic() + 20
        while session_id not in cancelled and time.monotonic() < deadline:
            time.sleep(0.02)
    result = {"stopReason": "end_turn"}
    if os.environ.get("MOCK_ACP_USAGE"):
        count = usage_totals.get(session_id, 0) + 1
        usage_totals[session_id] = count
        result["usage"] = {"inputTokens": count * 100, "outputTokens": count * 20, "totalTokens": count * 120, "cachedReadTokens": count * 40, "thoughtTokens": count * 5}
    if session_id in cancelled:
        cancelled.discard(session_id)
        result["stopReason"] = "cancelled"
    response(request_id, result)


MOCK_MODELS = {
    "availableModels": [
        {"modelId": "mockprov:mock-model-a", "name": "MockProv · mock-model-a", "description": "Provider: mockprov • current"},
        {"modelId": "mockprov:mock-model-b", "name": "MockProv · mock-model-b", "description": "Provider: mockprov"},
        {"modelId": "otherprov:other-model", "name": "OtherProv · other-model", "description": "Provider: otherprov"},
    ],
    "currentModelId": "mockprov:mock-model-a",
}

MOCK_MODEL_CONFIG = {
    "id": "model",
    "category": "model",
    "name": "Model",
    "type": "select",
    "currentValue": "mockprov/mock-model-a",
    "options": [
        {"name": "mock-model-a", "value": "mockprov/mock-model-a"},
        {"name": "mock-model-b", "value": "mockprov/mock-model-b"},
        {"name": "other-model", "value": "otherprov/other-model"},
    ],
}


def main() -> None:
    # Hermes CLI arguments are intentionally accepted and ignored.
    for raw in sys.stdin:
        try:
            request = json.loads(raw)
        except json.JSONDecodeError:
            continue
        method = request.get("method")
        params = request.get("params") or {}
        request_id = request.get("id")
        if method == "initialize":
            response(
                request_id,
                {
                    "protocolVersion": 1,
                    "agentCapabilities": {"loadSession": True},
                    "agentInfo": {"name": "viewer-mock-acp", "version": "0.1.0"},
                },
            )
        elif method == "session/new":
            result: dict[str, Any] = {"sessionId": "mock-session-" + uuid.uuid4().hex}
            if os.environ.get("MOCK_ACP_PLAIN_SESSION_NEW") != "1":
                result["models"] = MOCK_MODELS
                result["configOptions"] = [MOCK_MODEL_CONFIG]
            response(request_id, result)
        elif method == "session/set_model":
            model_id = str(params.get("modelId", ""))
            known = {m["modelId"] for m in MOCK_MODELS["availableModels"]}
            if model_id in known:
                MOCK_MODELS["currentModelId"] = model_id
                response(request_id, {})
            else:
                response(request_id, error={"code": -32602, "message": f"unknown model: {model_id}"})
        elif method == "session/set_config_option":
            config_id = str(params.get("configId", ""))
            value = str(params.get("value", ""))
            known = {c["value"] for c in MOCK_MODEL_CONFIG["options"]}
            if config_id == "model" and value in known:
                MOCK_MODEL_CONFIG["currentValue"] = value
                response(request_id, {"configOptions": [MOCK_MODEL_CONFIG]})
            else:
                response(request_id, error={"code": -32602, "message": f"Invalid params: model not found: {value}"})
        elif method == "session/load":
            if os.environ.get("MOCK_ACP_REJECT_LOAD") == "1":
                response(request_id, error={"code": -32001, "message": "session not found"})
            else:
                response(request_id, {"loaded": True})
        elif method == "session/prompt":
            threading.Thread(target=run_prompt, args=(request_id, params), daemon=True).start()
        elif method == "session/cancel":
            cancelled.add(str(params.get("sessionId", "")))
        elif request_id is not None:
            response(request_id, error={"code": -32601, "message": "method not found"})


if __name__ == "__main__":
    main()
