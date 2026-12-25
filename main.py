import asyncio
import json
import os
import secrets
import shutil
import signal
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Dict, List, Optional

import decky

try:
    import aiohttp  # type: ignore
except ImportError:  # pragma: no cover - optional outside Decky runtime
    aiohttp = None


class Plugin:
    def __init__(self) -> None:
        self._proc: Optional[asyncio.subprocess.Process] = None
        self._port: Optional[int] = None
        self._secret: str = ""
        self._runtime_bin: Optional[str] = None
        self._ws_task: Optional[asyncio.Task] = None
        self._drain_tasks: List[asyncio.Task] = []
        self._opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    async def _main(self) -> None:
        self._secret = secrets.token_hex(32)
        src_binary = os.path.join(decky.DECKY_PLUGIN_DIR, "bin", "ps-chat-daemon")
        settings_dir = decky.DECKY_PLUGIN_SETTINGS_DIR
        runtime_dir = getattr(decky, "DECKY_PLUGIN_RUNTIME_DIR", "/tmp")

        # Execute from a runtime copy so Decky ZIP reinstalls never hit ETXTBSY
        # when overwriting bin/ps-chat-daemon in place.
        binary = src_binary
        if os.path.exists(src_binary):
            os.makedirs(runtime_dir, exist_ok=True)
            # Sweep any stale daemon copies left behind by crashes, reboots, or updates.
            try:
                for entry in os.listdir(runtime_dir):
                    if entry.startswith(("ps-chat-daemon-", "ps5-chat-daemon-")):
                        try:
                            os.remove(os.path.join(runtime_dir, entry))
                        except OSError:
                            pass
            except OSError:
                pass
            runtime_bin = os.path.join(
                runtime_dir, f"ps-chat-daemon-{os.getpid()}-{secrets.token_hex(4)}"
            )
            tmp_bin = f"{runtime_bin}.tmp"
            shutil.copy2(src_binary, tmp_bin)
            os.chmod(tmp_bin, 0o755)
            os.replace(tmp_bin, runtime_bin)
            binary = runtime_bin
            self._runtime_bin = runtime_bin

        env = os.environ.copy()
        env["PS_CHAT_IPC_SECRET"] = self._secret

        decky.logger.info("Starting ps-chat-daemon sidecar")
        try:
            self._proc = await asyncio.create_subprocess_exec(
                binary,
                "--settings-dir",
                settings_dir,
                stdout=asyncio.subprocess.PIPE,
                stderr=asyncio.subprocess.PIPE,
                env=env,
                start_new_session=True,
            )
            assert self._proc.stdout is not None
            line = await asyncio.wait_for(self._proc.stdout.readline(), timeout=10.0)
            banner = json.loads(line.decode("utf-8").strip())
            self._port = int(banner["port"])
        except Exception:
            await self._terminate_proc()
            self._cleanup_runtime_bin()
            raise
        decky.logger.info(f"ps-chat-daemon listening on 127.0.0.1:{self._port}")
        if getattr(self._proc, "stdout", None) is not None and hasattr(self._proc.stdout, "read"):
            self._drain_tasks.append(asyncio.create_task(self._drain_stream(self._proc.stdout, False)))
        if getattr(self._proc, "stderr", None) is not None and hasattr(self._proc.stderr, "read"):
            self._drain_tasks.append(asyncio.create_task(self._drain_stream(self._proc.stderr, True)))
        self._ws_task = asyncio.create_task(self._start_ws_listener())

    def _signal_proc(self, proc: Any, sig: int) -> None:
        pid = getattr(proc, "pid", None)
        if pid and hasattr(os, "killpg"):
            try:
                os.killpg(pid, sig)
                return
            except OSError:
                pass
        try:
            if sig == signal.SIGKILL:
                proc.kill()
            else:
                proc.terminate()
        except Exception:
            pass

    async def _terminate_proc(self) -> None:
        proc = self._proc
        self._proc = None
        if proc is None:
            return
        if getattr(proc, "returncode", None) is None:
            try:
                self._signal_proc(proc, signal.SIGTERM)
                await asyncio.wait_for(proc.wait(), timeout=1.0)
            except Exception:
                try:
                    self._signal_proc(proc, signal.SIGKILL)
                    await asyncio.wait_for(proc.wait(), timeout=1.0)
                except Exception:
                    pass

    def _cleanup_runtime_bin(self) -> None:
        if self._runtime_bin:
            try:
                os.remove(self._runtime_bin)
            except OSError:
                pass
            self._runtime_bin = None

    async def _drain_stream(self, stream: Any, log_lines: bool = False) -> None:
        try:
            while True:
                line = await stream.readline()
                if not line:
                    return
                if log_lines:
                    text = line.decode("utf-8", errors="replace").strip()
                    if text:
                        decky.logger.info(f"[daemon] {text}")
        except asyncio.CancelledError:
            raise
        except Exception:
            return

    async def _unload(self) -> None:
        tasks = [*self._drain_tasks, *([self._ws_task] if self._ws_task else [])]
        self._drain_tasks = []
        self._ws_task = None
        for task in tasks:
            task.cancel()
        if tasks:
            try:
                await asyncio.wait_for(
                    asyncio.gather(*tasks, return_exceptions=True),
                    timeout=1.5,
                )
            except asyncio.TimeoutError:
                decky.logger.warning("Timed out waiting for background tasks to cancel during unload")

        await self._terminate_proc()
        self._cleanup_runtime_bin()
        self._port = None

    async def _forward_event(self, payload: Dict[str, Any]) -> None:
        await decky.emit("ps_chat_event", payload)

    async def _start_ws_listener(self) -> None:
        if aiohttp is None or self._port is None:
            return
        url = f"ws://127.0.0.1:{self._port}/ws"
        headers = {"Authorization": f"Bearer {self._secret}"}
        while True:
            try:
                async with aiohttp.ClientSession(headers=headers) as session:
                    async with session.ws_connect(url) as ws:
                        async for msg in ws:
                            if msg.type == aiohttp.WSMsgType.TEXT:
                                await self._forward_event(json.loads(msg.data))
            except asyncio.CancelledError:
                raise
            except Exception as exc:
                decky.logger.warning(f"WS listener reconnecting after error: {exc}")
                await asyncio.sleep(2.0)

    def _http_call_sync(
        self, method: str, path: str, body: Optional[Dict[str, Any]] = None
    ) -> Dict[str, Any]:
        if self._port is None:
            raise RuntimeError("ps-chat-daemon is not running")
        url = f"http://127.0.0.1:{self._port}{path}"
        data = json.dumps(body).encode("utf-8") if body is not None else None
        headers = {"Authorization": f"Bearer {self._secret}"}
        if data is not None:
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with self._opener.open(req, timeout=10.0) as resp:
                raw = resp.read().decode("utf-8")
                return json.loads(raw) if raw else {"ok": True}
        except urllib.error.HTTPError as err:
            raw = err.read().decode("utf-8", errors="replace")
            try:
                parsed = json.loads(raw)
                parsed.setdefault("status", err.code)
                return parsed
            except Exception:
                return {"error": raw or str(err), "status": err.code}
        except (urllib.error.URLError, TimeoutError, OSError) as err:
            return {"error": str(err)}

    async def _call(
        self, method: str, path: str, body: Optional[Dict[str, Any]] = None
    ) -> Dict[str, Any]:
        return await asyncio.to_thread(self._http_call_sync, method, path, body)

    async def get_state(self) -> Dict[str, Any]:
        return await self._call("GET", "/state")

    async def start_qr_login(self) -> Dict[str, Any]:
        return await self._call("POST", "/auth/qr/start", {})

    async def submit_npsso(self, npsso: str) -> Dict[str, Any]:
        return await self._call("POST", "/auth/npsso", {"npsso": npsso})

    async def sign_out(self) -> Dict[str, Any]:
        return await self._call("POST", "/auth/signout", {})

    async def disconnect_psn(self) -> Dict[str, Any]:
        return await self._call("POST", "/connection/disconnect", {})

    async def connect_psn(self) -> Dict[str, Any]:
        return await self._call("POST", "/connection/connect", {})

    async def set_online_status(self, status: str) -> Dict[str, Any]:
        return await self._call("PUT", "/presence", {"status": status})

    async def create_party(
        self, name: str, open_party: bool = True, invite_account_ids: Optional[List[str]] = None
    ) -> Dict[str, Any]:
        return await self._call(
            "POST",
            "/parties",
            {"name": name, "open": open_party, "inviteAccountIds": invite_account_ids or []},
        )

    async def join_party(self, party_id: str) -> Dict[str, Any]:
        return await self._call("POST", f"/parties/{urllib.parse.quote(party_id, safe='')}/join", {})

    async def invite_to_party(self, party_id: str, account_ids: List[str]) -> Dict[str, Any]:
        return await self._call(
            "POST",
            f"/parties/{urllib.parse.quote(party_id, safe='')}/invite",
            {"accountIds": account_ids},
        )

    async def leave_party(self) -> Dict[str, Any]:
        return await self._call("POST", "/parties/leave", {})

    async def respond_invite(
        self, invite_id: str, accept: bool, party_id: str = ""
    ) -> Dict[str, Any]:
        return await self._call(
            "POST",
            f"/invites/{urllib.parse.quote(invite_id, safe='')}/respond",
            {"accept": accept, "partyId": party_id},
        )

    async def get_messages(self, group_id: str, cursor: str = "") -> Dict[str, Any]:
        qs = f"?cursor={urllib.parse.quote(cursor, safe='')}" if cursor else ""
        return await self._call("GET", f"/chats/{urllib.parse.quote(group_id, safe='')}/messages{qs}")

    async def send_message(self, group_id: str, body: str) -> Dict[str, Any]:
        return await self._call(
            "POST", f"/chats/{urllib.parse.quote(group_id, safe='')}/messages", {"body": body}
        )

    async def create_dm(self, account_id: str, online_id: str = "") -> Dict[str, Any]:
        payload: Dict[str, Any] = {"accountId": account_id}
        if online_id:
            payload["onlineId"] = online_id
        return await self._call("POST", "/chats/dm", payload)

    async def start_group_voice(self, group_id: str) -> Dict[str, Any]:
        return await self._call("POST", f"/chats/{urllib.parse.quote(group_id, safe='')}/voice", {})

    async def set_voice_controls(self, controls: Dict[str, Any]) -> Dict[str, Any]:
        return await self._call("POST", "/voice/controls", controls)

    async def set_audio_mix(self, balance: float) -> Dict[str, Any]:
        return await self._call("POST", "/audio/mix", {"balance": balance})

    async def list_audio_devices(self) -> Dict[str, Any]:
        return await self._call("GET", "/audio/devices")

    async def set_audio_devices(
        self,
        input_id: str = "",
        output_id: str = "",
        mic_agc_locked: Optional[bool] = None,
        party_sounds_enabled: Optional[bool] = None,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {}
        if input_id:
            payload["inputId"] = input_id
        if output_id:
            payload["outputId"] = output_id
        if mic_agc_locked is not None:
            payload["micAgcLocked"] = mic_agc_locked
        if party_sounds_enabled is not None:
            payload["partySoundsEnabled"] = party_sounds_enabled
        return await self._call("POST", "/audio/devices", payload)

    async def export_diagnostics(self) -> Dict[str, Any]:
        state = await self.get_state()
        return {
            "daemonRunning": self._port is not None,
            "authenticated": bool(state.get("authenticated")),
            "presenceWriteDegraded": bool(state.get("presenceWriteDegraded")),
            "voiceConnected": bool((state.get("voice") or {}).get("connected")),
        }
