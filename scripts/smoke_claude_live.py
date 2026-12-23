#!/usr/bin/env python3
"""Live black-box verification of viewer.agent-claude against the real ACP
adapter (@agentclientprotocol/claude-agent-acp) and the configured Claude
endpoint (e.g. Kimi via ~/.claude/settings.json). Not part of smoke_all.sh:
it consumes real model quota and needs a working claude-agent-acp install.

Requires VIEWERD_BIN. Honors CLAUDE_CODE_EXECUTABLE (defaults to
~/.local/bin/claude when present).
"""
from __future__ import annotations
import asyncio, json, os, socket, sqlite3, subprocess, sys, tempfile, time
from pathlib import Path
from typing import Any, Callable

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
from sdk import BusClient  # noqa: E402

CALLER = {"id": "claude-live-smoke", "version": "0.1.0", "slots": {}, "emits": {}}
TURN_TIMEOUT = 240.0

def free_port() -> int:
    with socket.socket() as sock: sock.bind(("127.0.0.1", 0)); return int(sock.getsockname()[1])
async def wait_for(probe: Callable[[], Any], timeout: float = 30.0) -> Any:
    deadline = asyncio.get_running_loop().time() + timeout
    while asyncio.get_running_loop().time() < deadline:
        if value := probe(): return value
        await asyncio.sleep(0.1)
    raise TimeoutError("claude live smoke condition timed out")
async def wait_port(port: int) -> None:
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        try:
            _, writer = await asyncio.open_connection("127.0.0.1", port); writer.close(); await writer.wait_closed(); return
        except OSError: await asyncio.sleep(0.05)
    raise TimeoutError(f"kernel port {port} did not open")

async def send(client: BusClient, chat_id: str, task_id: str, text: str, role_id: str) -> dict[str, Any]:
    return await client.request("chat:_:send-message", {"chat_id": chat_id, "task_id": task_id, "text": text, "role_ids": [role_id], "idempotency_key": f"live-{time.time_ns()}"})

async def run() -> None:
    viewerd, port = Path(os.environ["VIEWERD_BIN"]), free_port()
    with tempfile.TemporaryDirectory(prefix="viewer-claude-live-") as temp:
        data_dir, log_path, work_root = Path(temp) / "data", Path(temp) / "viewerd.log", Path(temp) / "work"
        work_root.mkdir()
        environment = dict(os.environ)
        local_claude = Path.home() / ".local/bin/claude"
        if "CLAUDE_CODE_EXECUTABLE" not in environment and local_claude.exists():
            environment["CLAUDE_CODE_EXECUTABLE"] = str(local_claude)
        with log_path.open("wb") as log:
            process = subprocess.Popen([str(viewerd), "--plugins=config-store,llm,viewer.agent-claude,chat", "--kernel-port", str(port), "--data-dir", str(data_dir)], env=environment, stdout=log, stderr=subprocess.STDOUT)
        client = BusClient(f"ws://127.0.0.1:{port}/ws", CALLER, request_timeout=60.0)
        messages: list[dict[str, Any]] = []; completions: list[dict[str, Any]] = []; catalogs: list[Any] = []; events: list[dict[str, Any]] = []
        try:
            await wait_port(port)
            async def collect_messages(frame: dict[str, Any]) -> None: messages.append(frame["value"])
            async def collect_completions(frame: dict[str, Any]) -> None: completions.append(frame["value"])
            async def collect_catalog(frame: dict[str, Any]) -> None: catalogs.append(frame["value"])
            async def collect_event(frame: dict[str, Any]) -> None: events.append(frame["value"])
            await client.subscribe("chat:*:message", collect_messages)
            await client.subscribe("chat:*:turn-completed", collect_completions)
            await client.subscribe("viewer.agent-claude:_:catalog", collect_catalog)
            await client.subscribe("viewer.agent-claude:_:event", collect_event)
            await client.connect()

            # Live protocol discovery: catalog mailbox, then an explicit refresh.
            await wait_for(lambda: catalogs and catalogs[-1] and catalogs[-1]["agent"] == "claude" and catalogs[-1]["providers"])
            refreshed = await client.request("viewer.agent-claude:_:catalog-refresh", {})
            catalog = refreshed["catalog"]
            models = [model for provider in catalog["providers"] for model in provider["models"]]
            assert catalog["agent"] == "claude" and models, catalog
            print("LIVE_CATALOG_SAMPLE", json.dumps(catalog, separators=(",", ":")))

            routing = {"default_routing_policy_id": "claude-policy", "routing_policies": [{"id": "claude-policy", "name": "Claude", "enabled": True, "auto_failover": False, "max_attempts": 1, "candidates": [{"id": "claude-default", "name": "Claude default", "agent_id": "claude", "provider_id": "default", "model_id": "", "enabled": True, "parameters": {}}]}]}
            await client.request("chat:_:routing:put", routing)
            role = await client.request("chat:_:roles:create", {"name": "Claude", "description": "claude live smoke", "prompt": "You are concise. Answer in English.", "provider": "claude", "routing_policy_id": "claude-policy"})
            chat = await client.request("chat:_:chats:create", {"name": "Claude live", "root": str(work_root), "type": "direct", "member_role_ids": [role["id"]]})
            task_id = (await client.request("chat:_:tasks:list", {"chat_id": chat["id"], "status": "open", "limit": 100}))["tasks"][0]["id"]

            # Turn 1: basic real prompt.
            await send(client, chat["id"], task_id, "Reply with exactly: VIEWER_CLAUDE_OK", role["id"])
            await wait_for(lambda: any(item["chat_id"] == chat["id"] for item in completions), TURN_TIMEOUT)
            done = next(item for item in completions if item["chat_id"] == chat["id"])
            assert done["stop_reason"] == "end_turn", done
            replies = [item for item in messages if item["chat_id"] == chat["id"] and item["role"] == "assistant" and "VIEWER_CLAUDE_OK" in item.get("text", "")]
            assert replies, "no assistant message carried VIEWER_CLAUDE_OK"
            print("LIVE_TURN1_REPLY_SAMPLE", json.dumps(replies[-1]["text"][:200], ensure_ascii=False))

            # Turn 2 (same Task): the persisted provider session must resume —
            # the model can only answer from the previous turn's context.
            await send(client, chat["id"], task_id, "What exact token did I ask you to reply with in my previous message? Reply with only that token.", role["id"])
            await wait_for(lambda: len([item for item in completions if item["chat_id"] == chat["id"]]) >= 2, TURN_TIMEOUT)
            recall = [item for item in messages if item["chat_id"] == chat["id"] and item["role"] == "assistant" and "VIEWER_CLAUDE_OK" in item.get("text", "")]
            assert len(recall) >= 2, "resumed session failed to recall the token"
            print("LIVE_TURN2_RECALL_SAMPLE", json.dumps(recall[-1]["text"][:200], ensure_ascii=False))

            # Turn 3: real tool use (file creation) with Viewer's auto-approved
            # permissions; verify tool events reach the bus and the file exists.
            await send(client, chat["id"], task_id, "Create a file named VIEWER_CLAUDE_PROBE.txt in the current directory containing the single word ok, then reply DONE.", role["id"])
            await wait_for(lambda: len([item for item in completions if item["chat_id"] == chat["id"]]) >= 3, TURN_TIMEOUT)
            probe_file = work_root / "VIEWER_CLAUDE_PROBE.txt"
            assert probe_file.exists() and "ok" in probe_file.read_text(), "tool turn did not create the probe file"
            tool_events = [item for item in events if item["block"]["kind"] in ("tool_call", "tool_update")]
            assert tool_events, "no tool events reached the bus"
            print("LIVE_TOOL_EVENT_SAMPLE", json.dumps(tool_events[0], separators=(",", ":"))[:400])

            database = sqlite3.connect(data_dir / "chat.sqlite3")
            try:
                assert database.execute("select count(*) from turn_events where chat_id=? and provider='claude/default'", (chat["id"],)).fetchone()[0] >= 3
                assert database.execute("select count(*) from turns where chat_id=? and agent='claude' and stop_reason='end_turn'", (chat["id"],)).fetchone()[0] == 3
                session_ids = {row[0] for row in database.execute("select provider_session_id from role_sessions where chat_id=?", (chat["id"],)).fetchall()}
                assert len(session_ids) == 1, session_ids
            finally: database.close()
            print("PASS claude live: catalog discovery -> real prompt -> session resume -> tool use -> turn-ended, DB rows persisted")
        except Exception:
            if log_path.exists(): print(log_path.read_text(errors="replace")[-4000:], file=sys.stderr)
            raise
        finally:
            await client.close(); process.terminate()
            try: process.wait(timeout=10)
            except subprocess.TimeoutExpired: process.kill(); process.wait(timeout=5)
            if process.returncode not in {0, -15}: raise RuntimeError(f"viewerd exited {process.returncode}:\n{log_path.read_text(errors='replace')[-4000:]}")

def main() -> None: asyncio.run(run()); print("PASS claude live smoke complete")
if __name__ == "__main__": main()
