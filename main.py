import asyncio
import json
import os
import secrets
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
        self._ws_task: Optional[asyncio.Task] = None

    async def _main(self) -> None:
        self._secret = secrets.token_hex(32)
        binary = os.path.join(decky.DECKY_PLUGIN_DIR, "bin", "ps5-chat-daemon")
        settings_dir = decky.DECKY_PLUGIN_SETTINGS_DIR

        env = os.environ.copy()
        env["PS5_CHAT_IPC_SECRET"] = self._secret

        decky.logger.info("Starting ps5-chat-daemon sidecar")
        self._proc = await asyncio.create_subprocess_exec(
            binary,
            "--settings-dir",
            settings_dir,
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE,
            env=env,
        )
        assert self._proc.stdout is not None
        line = await asyncio.wait_for(self._proc.stdout.readline(), timeout=10.0)
        banner = json.loads(line.decode("utf-8").strip())
        self._port = int(banner["port"])
        decky.logger.info(f"ps5-chat-daemon listening on 127.0.0.1:{self._port}")
        self._ws_task = asyncio.create_task(self._start_ws_listener())

    async def _unload(self) -> None:
        if self._ws_task is not None:
            self._ws_task.cancel()
            try:
                await self._ws_task
            except asyncio.CancelledError:
                pass
            self._ws_task = None

        if self._proc is not None:
            try:
                self._proc.terminate()
                await asyncio.wait_for(self._proc.wait(), timeout=3.0)
            except Exception:
                pass
            self._proc = None
        self._port = None

    async def _forward_event(self, payload: Dict[str, Any]) -> None:
        await decky.emit("ps5_chat_event", payload)

    async def _start_ws_listener(self) -> None:
        if aiohttp is None or self._port is None:
            return
        url = f"http://127.0.0.1:{self._port}/ws"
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
            raise RuntimeError("ps5-chat-daemon is not running")
        url = f"http://127.0.0.1:{self._port}{path}"
        data = json.dumps(body).encode("utf-8") if body is not None else None
        headers = {"Authorization": f"Bearer {self._secret}"}
        if data is not None:
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=10.0) as resp:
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
        return await self._call("POST", f"/parties/{urllib.parse.quote(party_id)}/join", {})

    async def leave_party(self) -> Dict[str, Any]:
        return await self._call("POST", "/parties/leave", {})

    async def respond_invite(
        self, invite_id: str, accept: bool, party_id: str = ""
    ) -> Dict[str, Any]:
        return await self._call(
            "POST",
            f"/invites/{urllib.parse.quote(invite_id)}/respond",
            {"accept": accept, "partyId": party_id},
        )

    async def get_messages(self, group_id: str, cursor: str = "") -> Dict[str, Any]:
        qs = f"?cursor={urllib.parse.quote(cursor)}" if cursor else ""
        return await self._call("GET", f"/chats/{urllib.parse.quote(group_id)}/messages{qs}")

    async def send_message(self, group_id: str, body: str) -> Dict[str, Any]:
        return await self._call(
            "POST", f"/chats/{urllib.parse.quote(group_id)}/messages", {"body": body}
        )

    async def start_group_voice(self, group_id: str) -> Dict[str, Any]:
        return await self._call("POST", f"/chats/{urllib.parse.quote(group_id)}/voice", {})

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
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {}
        if input_id:
            payload["inputId"] = input_id
        if output_id:
            payload["outputId"] = output_id
        if mic_agc_locked is not None:
            payload["micAgcLocked"] = mic_agc_locked
        return await self._call("POST", "/audio/devices", payload)

    async def export_diagnostics(self) -> Dict[str, Any]:
        state = await self.get_state()
        return {
            "daemonRunning": self._port is not None,
            "authenticated": bool(state.get("authenticated")),
            "presenceWriteDegraded": bool(state.get("presenceWriteDegraded")),
            "voiceConnected": bool((state.get("voice") or {}).get("connected")),
        }
