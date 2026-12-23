#!/usr/bin/env python3
"""End-to-end smoke checks for the assembled single-binary viewerd."""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path
from typing import Any, Callable

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from sdk import BusClient, RpcError  # noqa: E402


CORE_IDS = {
    "bus-inspector",
    "config-store",
    "viewer.agent-hermes",
    "viewer.agent-codex",
    "viewer.agent-opencode",
    "viewer.agent-claude",
    "instance-store",
    "file-service",
    "chat",
    "voice",
    "terminal",
    "supervisor",
    "gateway",
}


def manifest(plugin_id: str) -> dict[str, Any]:
    return {"id": plugin_id, "version": "1.0.0", "slots": {}, "emits": {}}


def free_port() -> int:
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


async def wait_for(probe: Callable[[], Any], timeout: float = 10.0) -> Any:
    deadline = asyncio.get_running_loop().time() + timeout
    while asyncio.get_running_loop().time() < deadline:
        value = probe()
        if value:
            return value
        await asyncio.sleep(0.03)
    raise TimeoutError("condition not met within timeout")


def http_bytes(url: str, body: bytes | None = None) -> tuple[int, bytes, Any]:
    request = urllib.request.Request(
        url,
        data=body,
        method="POST" if body is not None else "GET",
        headers={"Content-Type": "application/octet-stream"} if body is not None else {},
    )
    with urllib.request.urlopen(request, timeout=10) as response:
        return response.status, response.read(), response.headers


class Viewerd:
    def __init__(self, binary: Path, gateway_port: int, kernel_port: int, data_dir: Path) -> None:
        self.gateway_port = gateway_port
        self.kernel_port = kernel_port
        self.log_path = data_dir.parent / "viewerd.log"
        self.command = [
            str(binary),
            "--host",
            "127.0.0.1",
            "--port",
            str(gateway_port),
            "--kernel-host",
            "127.0.0.1",
            "--kernel-port",
            str(kernel_port),
            "--data-dir",
            str(data_dir),
        ]
        self.process: subprocess.Popen[bytes] | None = None

    def start(self) -> None:
        log = self.log_path.open("ab")
        try:
            self.process = subprocess.Popen(self.command, stdout=log, stderr=log)
        finally:
            log.close()

    def assert_running(self) -> None:
        if self.process is not None and self.process.poll() is not None:
            raise AssertionError(
                f"viewerd exited with {self.process.returncode}:\n{self.log_path.read_text(errors='replace')[-6000:]}"
            )

    async def wait_http(self) -> str:
        url = f"http://127.0.0.1:{self.gateway_port}/"
        deadline = asyncio.get_running_loop().time() + 10
        while asyncio.get_running_loop().time() < deadline:
            self.assert_running()
            try:
                return await asyncio.to_thread(
                    lambda: urllib.request.urlopen(url, timeout=0.5).read().decode("utf-8")
                )
            except OSError:
                await asyncio.sleep(0.05)
        raise TimeoutError("gateway did not become ready")

    async def terminate_cleanly(self) -> None:
        process = self.process
        assert process is not None
        process.send_signal(signal.SIGTERM)
        try:
            code = await asyncio.wait_for(asyncio.to_thread(process.wait), 10)
        except TimeoutError:
            process.kill()
            await asyncio.to_thread(process.wait)
            raise AssertionError("viewerd did not exit within 10 seconds")
        assert code == 0, self.log_path.read_text(errors="replace")[-6000:]


async def run(args: argparse.Namespace) -> None:
    with tempfile.TemporaryDirectory(prefix="viewer-single-binary-") as temporary:
        temp = Path(temporary)
        data_dir = temp / "data"
        gateway_port, kernel_port = free_port(), free_port()
        while kernel_port == gateway_port:
            kernel_port = free_port()
        daemon = Viewerd(Path(args.viewerd_bin), gateway_port, kernel_port, data_dir)
        daemon.start()
        clients: list[BusClient] = []
        try:
            index = await daemon.wait_http()
            assert "Viewer frontend has not been built" in index
            print("PASS embedded frontend index")

            gateway = BusClient(
                f"ws://127.0.0.1:{gateway_port}/ws",
                manifest("single-binary-gateway-client"),
                reconnect=False,
            )
            registry_ids: set[str] = set()
            registry_entries: dict[str, dict[str, Any]] = {}

            async def registry_handler(frame: dict[str, Any]) -> None:
                registry_ids.clear()
                registry_entries.clear()
                for entry in frame["value"]:
                    plugin_id = entry["manifest"]["id"]
                    registry_ids.add(plugin_id)
                    registry_entries[plugin_id] = entry

            await gateway.subscribe("plugins:_:list", registry_handler)
            await gateway.connect()
            clients.append(gateway)
            await wait_for(lambda: CORE_IDS <= registry_ids)
            assert CORE_IDS <= registry_ids, registry_ids
            assert all(
                registry_entries[plugin_id]["managed"] is False for plugin_id in CORE_IDS
            )
            print("PASS gateway /ws registry contains all 12 resident plugins")

            # Startup traffic can exceed the snapshot's 800 KiB response budget.
            # Clear it so this assertion checks the operations exercised below.
            await gateway.request("bus-inspector:_:clear")
            await gateway.request(
                "config:_:set",
                {"plugin": "m4-smoke", "key": "answer", "value": "persisted-value"},
            )
            assert await gateway.request(
                "config:_:get", {"plugin": "m4-smoke", "key": "answer"}
            ) == "persisted-value"
            print("PASS config set/get")

            await gateway.request(
                "instance:_:set",
                {"plugin": "m4-smoke", "instance": "one", "value": {"count": 4}},
            )
            assert await gateway.request(
                "instance:_:get", {"plugin": "m4-smoke", "instance": "one"}
            ) == {"count": 4}
            print("PASS instance set/get")

            upload_dir = temp / "uploads"
            upload_dir.mkdir()
            upload_content = bytes(range(256)) * 8192 + b"large-upload-tail"
            upload_ticket = await gateway.request(
                "file:_:upload:ticket",
                {"dir": str(upload_dir), "name": "large.bin", "overwrite": False},
            )
            assert upload_ticket["url"].startswith("/api/files/upload?ticket=")
            upload_url = f"http://127.0.0.1:{gateway_port}{upload_ticket['url']}"
            status, response_body, _ = await asyncio.to_thread(http_bytes, upload_url, upload_content)
            assert status == 201 and json.loads(response_body)["size"] == len(upload_content)
            assert (upload_dir / "large.bin").read_bytes() == upload_content
            listing = await gateway.request("file:_:list", {"path": str(upload_dir)})
            assert [(entry["name"], entry["size"]) for entry in listing["entries"]] == [
                ("large.bin", len(upload_content))
            ]
            size_events: asyncio.Queue[dict[str, Any]] = asyncio.Queue()

            async def size_progress(frame: dict[str, Any]) -> None:
                await size_events.put(frame["value"])

            await gateway.subscribe("file:_:du:progress", size_progress)
            queued = await gateway.request("file:_:du", {"path": str(upload_dir)}, timeout=10)
            assert queued["status"] in {"queued", "running"}
            while True:
                sized = await asyncio.wait_for(size_events.get(), 10)
                if sized["path"] == str(upload_dir) and sized["done"]:
                    break
            assert sized["size"] == len(upload_content) and sized["files"] == 1
            assert sized["directories"] == 1 and sized["complete"] is True
            await gateway.unsubscribe("file:_:du:progress", size_progress)
            read_ticket = await gateway.request("file:_:ticket", {"path": str(upload_dir / "large.bin")})
            download_url = f"http://127.0.0.1:{gateway_port}{read_ticket['url']}&download=1"
            status, downloaded, headers = await asyncio.to_thread(http_bytes, download_url)
            assert status == 200 and downloaded == upload_content
            assert "attachment" in headers.get("Content-Disposition", "")
            try:
                await gateway.request(
                    "file:_:upload:ticket",
                    {"dir": str(upload_dir), "name": "large.bin", "overwrite": False},
                )
            except RpcError as exc:
                assert exc.code == "already_exists"
            else:
                raise AssertionError("existing upload target did not conflict")
            for channel, ticket in (
                ("file:_:upload:resolve", read_ticket["ticket"]),
                ("file:_:ticket:resolve", upload_ticket["ticket"]),
            ):
                try:
                    await gateway.request(channel, {"ticket": ticket})
                except RpcError as exc:
                    assert exc.code == "invalid_ticket"
                else:
                    raise AssertionError(f"cross-use ticket accepted by {channel}")
            overwrite_ticket = await gateway.request(
                "file:_:upload:ticket",
                {"dir": str(upload_dir), "name": "large.bin", "overwrite": True},
            )
            replacement = b"confirmed-overwrite\x00\xff"
            overwrite_url = f"http://127.0.0.1:{gateway_port}{overwrite_ticket['url']}"
            status, _, _ = await asyncio.to_thread(http_bytes, overwrite_url, replacement)
            assert status == 201 and (upload_dir / "large.bin").read_bytes() == replacement
            assert not list(upload_dir.glob("*.upload-*"))
            made = await gateway.request(
                "file:_:mkdir", {"dir": str(upload_dir), "name": "nested"}
            )
            assert made["is_dir"] is True and made["path"] == str(upload_dir / "nested")
            (upload_dir / "nested" / "child.txt").write_text("remove me")
            directories_only = await gateway.request(
                "file:_:list", {"path": str(upload_dir), "dirs_only": True}
            )
            assert [entry["name"] for entry in directories_only["entries"]] == ["nested"]
            removed = await gateway.request("file:_:delete", {"path": made["path"]})
            assert removed["deleted"] is True and not (upload_dir / "nested").exists()
            paged_dir = upload_dir / "paged"
            paged_dir.mkdir()
            for index in range(205):
                (paged_dir / f"{index:03d}.txt").write_bytes(b"x")
            paged_entries: list[dict[str, Any]] = []
            offset = 0
            for expected_count in (100, 100, 5):
                page = await gateway.request(
                    "file:_:list", {"path": str(paged_dir), "offset": offset, "limit": 100}
                )
                assert len(page["entries"]) == expected_count
                assert page["next_offset"] == offset + expected_count
                assert page["has_more"] is (expected_count == 100)
                paged_entries.extend(page["entries"])
                offset = page["next_offset"]
            assert len({entry["path"] for entry in paged_entries}) == 205
            await gateway.request("file:_:delete", {"path": str(paged_dir)})
            print("PASS file upload/list-pagination/du-progress/download/conflict/ticket-separation/overwrite/mkdir/dirs-only/delete")

            outputs: dict[str, list[str]] = {}

            async def terminal_output(frame: dict[str, Any]) -> None:
                terminal_id = frame["channel"].split(":")[1]
                outputs.setdefault(terminal_id, []).append(frame["value"]["data"])

            await gateway.subscribe("terminal:*:output", terminal_output)
            created = await gateway.request("terminal:_:create")
            terminal_id = created["id"]
            outputs[terminal_id] = []
            marker = f"M4_TERMINAL_{time.time_ns()}"
            await gateway.request(
                f"terminal:{terminal_id}:write", {"data": f"echo {marker}\n"}
            )
            await wait_for(lambda: marker in "".join(outputs[terminal_id]))
            await gateway.request(f"terminal:{terminal_id}:kill")
            print("PASS terminal create/write/output/close")

            await asyncio.sleep(0.15)
            channels: set[str] = set()
            before_seq = None
            # Responses are newest-first and capped by encoded bytes, not just
            # entry count; page backward instead of assuming one 1000-row page.
            for _ in range(50):
                snapshot_request: dict[str, Any] = {"limit": 1000}
                if before_seq is not None:
                    snapshot_request["before_seq"] = before_seq
                snapshot = await gateway.request(
                    "bus-inspector:_:snapshot", snapshot_request, timeout=5
                )
                entries = snapshot["entries"]
                if not entries:
                    break
                channels.update(entry["channel"] for entry in entries)
                before_seq = entries[-1]["seq"]
            required_channels = {
                "config:_:set",
                "config:_:get",
                "instance:_:set",
                "instance:_:get",
                "terminal:_:create",
                f"terminal:{terminal_id}:write",
            }
            assert required_channels <= channels, required_channels - channels
            print("PASS inspector recorded assembled traffic")

            direct = BusClient(
                f"ws://127.0.0.1:{kernel_port}/ws",
                manifest("external-plugin-smoke"),
                reconnect=False,
            )
            direct_ids: set[str] = set()

            async def direct_registry(frame: dict[str, Any]) -> None:
                direct_ids.update(entry["manifest"]["id"] for entry in frame["value"])

            await direct.subscribe("plugins:_:list", direct_registry)
            await direct.connect()
            clients.append(direct)
            await wait_for(lambda: CORE_IDS <= direct_ids)
            assert await direct.request(
                "config:_:get", {"plugin": "m4-smoke", "key": "answer"}
            ) == "persisted-value"
            print("PASS external-style direct kernel client registry/RPC")

            await daemon.terminate_cleanly()
            print("PASS SIGTERM clean exit within 10s")
            await asyncio.gather(*(client.close() for client in clients), return_exceptions=True)
            clients.clear()

            daemon = Viewerd(Path(args.viewerd_bin), gateway_port, kernel_port, data_dir)
            daemon.start()
            await daemon.wait_http()
            persisted = BusClient(
                f"ws://127.0.0.1:{gateway_port}/ws",
                manifest("persistence-smoke"),
                reconnect=False,
            )
            await persisted.connect()
            clients.append(persisted)
            assert await persisted.request(
                "config:_:get", {"plugin": "m4-smoke", "key": "answer"}
            ) == "persisted-value"
            print("PASS restart preserves config value")
            await persisted.close()
            clients.clear()
            await daemon.terminate_cleanly()
            print("PASS single-binary smoke complete")
        except Exception:
            if daemon.log_path.exists():
                print("--- viewerd log tail ---", file=sys.stderr)
                print(daemon.log_path.read_text(errors="replace")[-6000:], file=sys.stderr)
            raise
        finally:
            await asyncio.gather(*(client.close() for client in clients), return_exceptions=True)
            if daemon.process is not None and daemon.process.poll() is None:
                daemon.process.terminate()
                try:
                    await asyncio.wait_for(asyncio.to_thread(daemon.process.wait), 3)
                except TimeoutError:
                    daemon.process.kill()
                    await asyncio.to_thread(daemon.process.wait)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--viewerd-bin",
        default=os.environ.get("VIEWERD_BIN", "/tmp/viewerd"),
    )
    asyncio.run(run(parser.parse_args()))


if __name__ == "__main__":
    main()
