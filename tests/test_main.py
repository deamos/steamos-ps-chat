import asyncio
import json
import os
import sys
import tempfile
import types
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from threading import Thread
from unittest.mock import AsyncMock, MagicMock, patch


def install_fake_decky():
    fake = types.ModuleType("decky")
    fake.DECKY_PLUGIN_DIR = "/tmp/ps-chat-plugin"
    fake.DECKY_PLUGIN_SETTINGS_DIR = "/tmp/ps-chat-settings"
    fake.DECKY_PLUGIN_RUNTIME_DIR = "/tmp/ps-chat-runtime"
    fake.logger = MagicMock()
    fake.emit = AsyncMock()
    sys.modules["decky"] = fake
    return fake


class TestMainSupervisor(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.decky = install_fake_decky()
        sys.modules.pop("main", None)

    async def test_main_spawns_sidecar_with_random_secret_and_unloads_cleanly(self):
        import main

        captured = {}

        class FakeProc:
            def __init__(self):
                self.stdout = self
                self.terminated = False
                self.returncode = None

            async def readline(self):
                return b'{"port": 45123}\n'

            def terminate(self):
                self.terminated = True
                self.returncode = 0

            async def wait(self):
                return 0

        fake_proc = FakeProc()

        async def fake_exec(*args, **kwargs):
            captured["args"] = args
            captured["env"] = kwargs.get("env", {})
            return fake_proc

        plugin = main.Plugin()
        with patch("asyncio.create_subprocess_exec", side_effect=fake_exec), \
             patch.object(plugin, "_start_ws_listener", new=AsyncMock()):
            await plugin._main()
            self.assertIn("PS_CHAT_IPC_SECRET", captured["env"])
            secret = captured["env"]["PS_CHAT_IPC_SECRET"]
            self.assertGreaterEqual(len(secret), 32)
            # Secret must never be passed on CLI argv
            self.assertNotIn(secret, " ".join(str(a) for a in captured["args"]))
            self.assertEqual(plugin._port, 45123)

            await plugin._unload()
            self.assertTrue(fake_proc.terminated)

    async def test_rpc_proxies_bearer_header_and_forwards_ws_events(self):
        import main

        seen_headers = {}
        seen_body = {}

        class Handler(BaseHTTPRequestHandler):
            def do_PUT(self):
                seen_headers["Authorization"] = self.headers.get("Authorization")
                length = int(self.headers.get("Content-Length", "0"))
                seen_body["data"] = json.loads(self.rfile.read(length).decode("utf-8"))
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"onlineStatus": "busy"}).encode("utf-8"))

            def log_message(self, format, *args):
                pass

        srv = HTTPServer(("127.0.0.1", 0), Handler)
        port = srv.server_address[1]
        th = Thread(target=srv.serve_forever, daemon=True)
        th.start()
        try:
            plugin = main.Plugin()
            plugin._port = port
            plugin._secret = "test-secret-token"

            res = await plugin.set_online_status("busy")
            self.assertEqual(seen_headers["Authorization"], "Bearer test-secret-token")
            self.assertEqual(seen_body["data"], {"status": "busy"})
            self.assertEqual(res["onlineStatus"], "busy")

            await plugin._forward_event({"type": "message", "groupId": "grp-1"})
            self.decky.emit.assert_awaited_once_with(
                "ps_chat_event", {"type": "message", "groupId": "grp-1"}
            )
        finally:
            srv.shutdown()
            srv.server_close()

    async def test_path_quoting_escapes_slashes_in_ids(self):
        import main

        plugin = main.Plugin()
        seen_paths = []

        async def fake_call(method, path, body=None):
            seen_paths.append(path)
            return {"ok": True}

        with patch.object(plugin, "_call", side_effect=fake_call):
            await plugin.join_party("../auth/signout")
            self.assertEqual(seen_paths[0], "/parties/..%2Fauth%2Fsignout/join")

    async def test_main_sweeps_stale_runtime_daemon_copies(self):
        import main

        with tempfile.TemporaryDirectory() as tmp:
            plugin_dir = os.path.join(tmp, "plugin")
            runtime_dir = os.path.join(tmp, "runtime")
            os.makedirs(os.path.join(plugin_dir, "bin"), exist_ok=True)
            os.makedirs(runtime_dir, exist_ok=True)

            src_bin = os.path.join(plugin_dir, "bin", "ps-chat-daemon")
            with open(src_bin, "wb") as f:
                f.write(b"fake-daemon")

            stale1 = os.path.join(runtime_dir, "ps-chat-daemon-11111")
            stale2 = os.path.join(runtime_dir, "ps5-chat-daemon-22222")
            keep = os.path.join(runtime_dir, "other-data.json")
            for p in (stale1, stale2, keep):
                with open(p, "w") as f:
                    f.write("x")

            self.decky.DECKY_PLUGIN_DIR = plugin_dir
            self.decky.DECKY_PLUGIN_RUNTIME_DIR = runtime_dir

            class FakeProc:
                def __init__(self):
                    self.stdout = self
                    self.returncode = None

                async def readline(self):
                    return b'{"port": 45124}\n'

                def terminate(self):
                    self.returncode = 0

                async def wait(self):
                    return 0

            plugin = main.Plugin()
            with patch("asyncio.create_subprocess_exec", new=AsyncMock(return_value=FakeProc())), \
                 patch.object(plugin, "_start_ws_listener", new=AsyncMock()):
                await plugin._main()
                self.assertFalse(os.path.exists(stale1))
                self.assertFalse(os.path.exists(stale2))
                self.assertTrue(os.path.exists(keep))
                runtime_bin = plugin._runtime_bin
                self.assertIsNotNone(runtime_bin)
                self.assertTrue(os.path.basename(runtime_bin).startswith(f"ps-chat-daemon-{os.getpid()}-"))
                self.assertTrue(os.path.exists(runtime_bin))
                await plugin._unload()
                self.assertFalse(os.path.exists(runtime_bin))

    async def test_main_cleans_up_proc_and_runtime_bin_when_banner_fails(self):
        import main

        with tempfile.TemporaryDirectory() as tmp:
            plugin_dir = os.path.join(tmp, "plugin")
            runtime_dir = os.path.join(tmp, "runtime")
            os.makedirs(os.path.join(plugin_dir, "bin"), exist_ok=True)
            os.makedirs(runtime_dir, exist_ok=True)
            with open(os.path.join(plugin_dir, "bin", "ps-chat-daemon"), "wb") as f:
                f.write(b"fake-daemon")

            self.decky.DECKY_PLUGIN_DIR = plugin_dir
            self.decky.DECKY_PLUGIN_RUNTIME_DIR = runtime_dir

            class FailingProc:
                def __init__(self):
                    self.stdout = self
                    self.returncode = None
                    self.terminated = False

                async def readline(self):
                    return b""

                def terminate(self):
                    self.terminated = True
                    self.returncode = 0

                async def wait(self):
                    return 0

            proc = FailingProc()
            plugin = main.Plugin()
            with patch("asyncio.create_subprocess_exec", new=AsyncMock(return_value=proc)):
                with self.assertRaises(json.JSONDecodeError):
                    await plugin._main()
            self.assertTrue(proc.terminated)
            self.assertIsNone(plugin._proc)
            self.assertIsNone(plugin._runtime_bin)
            self.assertEqual(os.listdir(runtime_dir), [])

    async def test_unload_times_out_stuck_background_task(self):
        import main

        plugin = main.Plugin()

        async def stuck_task():
            try:
                await asyncio.sleep(30)
            except asyncio.CancelledError:
                await asyncio.sleep(30)

        plugin._ws_task = asyncio.create_task(stuck_task())
        await asyncio.sleep(0)
        await asyncio.wait_for(plugin._unload(), timeout=2.5)
        self.assertIsNone(plugin._ws_task)
        self.decky.logger.warning.assert_called()


if __name__ == "__main__":
    unittest.main()
