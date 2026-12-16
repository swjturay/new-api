import contextlib
from email.message import Message
import errno
import importlib.util
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest import mock
import urllib.request
from urllib.response import addinfourl


SCRIPT_DIR = Path(__file__).resolve().parents[1] / "web" / "public" / "scripts"
HELPER = SCRIPT_DIR / "aigw-setup.py"
API_KEY = "sk-test-never-print-9835"
POWERSHELL = shutil.which("powershell") or shutil.which("pwsh")
spec = importlib.util.spec_from_file_location("aigw_setup", HELPER)
setup = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = setup
with mock.patch.object(sys, "dont_write_bytecode", True):
    spec.loader.exec_module(setup)


class SetupTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.home = Path(directory.name)
        self.codex = self.home / ".codex" / "config.toml"
        self.auth = self.codex.with_name("auth.json")
        self.claude = self.home / ".claude" / "settings.json"
        self.opencode = self.home / ".config" / "opencode" / "opencode.json"
        self.env = {
            key: value
            for key, value in os.environ.items()
            if not key.startswith("AIGW_SETUP_") and key not in {"CODEX_HOME", "T3CODE_HOME", "T3_STATE_DIR"}
        }
        self.env.update(
            AIGW_SETUP_CONFIG_DIR=str(self.home),
            AIGW_SETUP_ENDPOINT="http://127.0.0.1:1/v1/",
            AIGW_SETUP_API_KEY=API_KEY,
            NO_PROXY="127.0.0.1",
            no_proxy="127.0.0.1",
        )

    def run_setup(self, *args, agent=None, endpoint=None, credentials=True, code=0, overrides=None):
        env = self.env.copy()
        if agent:
            env["AIGW_SETUP_AGENT"] = agent
        if endpoint:
            env["AIGW_SETUP_ENDPOINT"] = endpoint
        if not credentials:
            env.pop("AIGW_SETUP_API_KEY")
            env.pop("AIGW_SETUP_ENDPOINT")
        if overrides:
            env.update(overrides)
        output, errors = io.StringIO(), io.StringIO()
        with mock.patch.dict(os.environ, env, clear=True), mock.patch.object(sys, "argv", [str(HELPER), *args]):
            with contextlib.redirect_stdout(output), contextlib.redirect_stderr(errors):
                result = setup.main()
        messages = output.getvalue() + errors.getvalue()
        self.assertNotIn(API_KEY, messages)
        self.assertEqual(result, code, messages)
        return messages

    def config(self, path):
        data = path.read_bytes()
        self.assertFalse(data.startswith(b"\xef\xbb\xbf"))
        if os.name != "nt":
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        return setup.parse_config(path, data)

    @contextlib.contextmanager
    def models_server(self, status=200, models=(), redirect=None):
        seen = []
        payload = json.dumps(
            {"data": [{"id": model} for model in models]} if status == 200 else {"error": API_KEY}
        ).encode()

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                seen.append((self.path, self.headers.get("Authorization")))
                self.send_response(status)
                if redirect:
                    self.send_header("Location", redirect)
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, *args):
                pass

        try:
            server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        except PermissionError as exc:
            if exc.errno not in {errno.EACCES, errno.EPERM}:
                raise
            # Exercise urllib's HTTP response handling in socket-restricted sandboxes.
            def respond(_, request):
                seen.append((request.selector, request.get_header("Authorization")))
                headers = Message()
                if redirect:
                    headers["Location"] = redirect
                response = addinfourl(io.BytesIO(payload), headers, request.full_url, status)
                response.msg = "Mock gateway response"
                return response

            with mock.patch.object(urllib.request.HTTPHandler, "http_open", respond):
                yield "http://127.0.0.1:1", seen
            return

        with server:
            worker = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
            worker.start()
            try:
                yield f"http://127.0.0.1:{server.server_port}", seen
            finally:
                server.shutdown()
                worker.join()

    @contextlib.contextmanager
    def otel_server(self, status=200):
        seen = []
        payload = b"{}" if status == 200 else json.dumps({"error": API_KEY}).encode()

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                length = int(self.headers.get("Content-Length") or 0)
                body = self.rfile.read(length) if length else b""
                seen.append((self.path, self.headers.get("Authorization"), json.loads(body.decode("utf-8"))))
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, *args):
                pass

        try:
            server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        except PermissionError as exc:
            if exc.errno not in {errno.EACCES, errno.EPERM}:
                raise
            def respond(_, request):
                body = request.data or b"{}"
                seen.append((request.selector, request.get_header("Authorization"), json.loads(body.decode("utf-8"))))
                headers = Message()
                response = addinfourl(io.BytesIO(payload), headers, request.full_url, status)
                response.msg = "Mock OTel response"
                return response

            with mock.patch.object(urllib.request.HTTPHandler, "http_open", respond):
                yield "http://127.0.0.1:1", seen
            return

        with server:
            worker = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
            worker.start()
            try:
                yield f"http://127.0.0.1:{server.server_port}", seen
            finally:
                server.shutdown()
                worker.join()

    def test_codex_default_sse_and_model_priority(self):
        self.codex.parent.mkdir()
        self.codex.write_text(
            '[model_providers."sub2api"]\nbase_url = "https://old.example"\n'
            '[model_providers.sub2api.http_headers]\nold = "remove"\n'
            '[profiles.custom]\nmodel = "保留"\n', encoding="utf-8"
        )
        with self.models_server(models=["gpt-5.4", "gpt-6.1-sol", "unrelated"]) as (root, seen):
            self.run_setup("--yes", "--skip-doctor", "--skip-verify", endpoint=root + "/v1/")
        self.assertEqual(seen, [("/v1/models", f"Bearer {API_KEY}")])
        config = self.config(self.codex)
        self.assertEqual(config["model_provider"], "OpenAI")
        self.assertEqual(config["model"], "gpt-6.1-sol")
        self.assertEqual(config["profiles"]["custom"]["model"], "保留")
        self.assertEqual(config["model_providers"], {"OpenAI": {
            "name": "OpenAI",
            "base_url": root + "/v1",
            "wire_api": "responses",
            "supports_websockets": False,
            "supports_standalone_web_search": False,
            "requires_openai_auth": False,
            "experimental_bearer_token": API_KEY,
            "http_headers": {"x-openai-actor-authorization": "local-image-extension"},
        }})
        self.assertFalse(self.auth.exists())

    def test_codex_replaces_stale_provider_credentials(self):
        self.codex.parent.mkdir()
        original = {
            "model_providers": {
                "OpenAI": {
                    "base_url": "https://old.example",
                    "env_key": "OLD_KEY",
                    "bearer_token_env_var": "OLD_BEARER_TOKEN",
                    "experimental_bearer_token": "old-token",
                    "http_headers": {"X-Custom-Auth": "old-header"},
                    "env_http_headers": {"Authorization": "OLD_AUTH"},
                    "query_params": {"api_key": "old-query-key"},
                },
                "other": {"name": "Other"},
            },
        }
        self.codex.write_text("\n".join(setup.toml_sections(original)), encoding="utf-8")
        self.run_setup("--yes", "--skip-doctor", "--skip-verify")
        providers = self.config(self.codex)["model_providers"]
        self.assertEqual(providers["other"], original["model_providers"]["other"])
        provider = providers["OpenAI"]
        for key in ("env_key", "bearer_token_env_var", "env_http_headers", "query_params"):
            self.assertNotIn(key, provider)
        self.assertEqual(provider["experimental_bearer_token"], API_KEY)
        self.assertEqual(provider["http_headers"], {"x-openai-actor-authorization": "local-image-extension"})

    def test_codex_model_selection_without_priority_match(self):
        self.codex.parent.mkdir()
        cases = (
            (["custom-codex-model"], "old-model", "custom-codex-model"),
            (["custom-codex-model", "existing-model"], "existing-model", "existing-model"),
            (["gpt-image-1", "DALL-E-3", "custom-codex-model", "another-model"], "old-model", "custom-codex-model"),
            (["gpt-image-1", "DALL-E-3"], "old-model", "gpt-image-1"),
            ([], "existing-model", "gpt-6.2-sol"),
        )
        for models, existing, expected in cases:
            with self.subTest(models=models, existing=existing):
                self.codex.write_text(f'model = "{existing}"\n', encoding="utf-8")
                with self.models_server(models=models) as (root, _):
                    self.run_setup("--yes", "--skip-doctor", "--skip-verify", endpoint=root)
                self.assertEqual(self.config(self.codex)["model"], expected)

    def test_codex_websocket_then_legacy(self):
        self.run_setup("--yes", "--websocket", "--skip-doctor", "--skip-verify")
        config = self.config(self.codex)
        self.assertTrue(config["model_providers"]["OpenAI"]["supports_websockets"])
        self.assertTrue(config["features"]["responses_websockets_v2"])
        self.assertEqual(config["model"], "gpt-6.2-sol")

        self.run_setup("--yes", "--auth-mode", "legacy", "--skip-doctor", "--skip-verify")
        config = self.config(self.codex)
        provider = config["model_providers"]["OpenAI"]
        self.assertTrue(provider["requires_openai_auth"])
        self.assertFalse(provider["supports_websockets"])
        self.assertFalse(config["features"]["responses_websockets_v2"])
        self.assertNotIn("experimental_bearer_token", provider)
        self.assertNotIn("http_headers", provider)
        self.assertEqual(self.config(self.auth), {"OPENAI_API_KEY": API_KEY})

    def test_claude_preserves_settings_and_writes_utf8(self):
        self.claude.parent.mkdir()
        self.claude.write_text('{"env":{"CUSTOM":"你好"},"permissions":{"deny":["Read"]}}', encoding="utf-8")
        self.run_setup("--yes", "--skip-verify", agent="claude", endpoint="https://gateway.example/gateway/v1/")
        config = self.config(self.claude)
        self.assertEqual(config["permissions"], {"deny": ["Read"]})
        self.assertEqual(config["env"], {
            "CUSTOM": "你好",
            "ANTHROPIC_BASE_URL": "https://gateway.example/gateway",
            "ANTHROPIC_AUTH_TOKEN": API_KEY,
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
        })
        self.assertIn("你好".encode("utf-8"), self.claude.read_bytes())

    def test_opencode_discovers_and_migrates_providers(self):
        with self.models_server(models=["gpt-6.2-sol", "claude-sonnet", "gemini-test", "deepseek-chat",
                                        "glm-5", "kimi-k2", "MiniMax-M3", "grok-4"]) as (root, seen):
            self.opencode.parent.mkdir(parents=True)
            self.opencode.write_text(json.dumps({
                "model": "shared-ai-openai/gpt-6.2-sol",
                "provider": {
                    "shared-ai-openai": {},
                    "legacy-gemini": {"options": {"baseURL": root + "/v1beta/"}},
                    "aigw-stale": {},
                    "other": {"options": {"baseURL": "https://other.example/v1"}},
                },
            }), encoding="utf-8")
            self.run_setup("--yes", "--skip-verify", agent="opencode", endpoint=root)
        self.assertEqual(seen, [("/v1/models", f"Bearer {API_KEY}")])
        config = self.config(self.opencode)
        self.assertEqual(config["$schema"], "https://opencode.ai/config.json")
        self.assertEqual(config["model"], "aigw-openai/gpt-6.2-sol")
        expected = {
            "openai": ("gpt-6.2-sol", "openai"),
            "anthropic": ("claude-sonnet", "anthropic"),
            "gemini": ("gemini-test", "google"),
            "deepseek": ("deepseek-chat", "openai-compatible"),
            "zhipu": ("glm-5", "openai-compatible"),
            "kimi": ("kimi-k2", "openai-compatible"),
            "minimax": ("MiniMax-M3", "openai-compatible"),
            "grok": ("grok-4", "openai-compatible"),
        }
        providers = config["provider"]
        self.assertEqual(set(providers), {"other", *(f"aigw-{family}" for family in expected)})
        for family, (model, package) in expected.items():
            with self.subTest(family=family):
                provider = providers[f"aigw-{family}"]
                suffix = "v1beta" if family == "gemini" else "v1"
                self.assertEqual(provider["npm"], f"@ai-sdk/{package}")
                self.assertEqual(provider["options"], {"baseURL": f"{root}/{suffix}", "apiKey": API_KEY})
                self.assertEqual(provider["models"], {model: {"name": model}})

    def test_opencode_manual_models_and_skip_verify(self):
        value = ' gpt-6-sol, glm-5 "preview"=beta , gpt-6-sol '
        cases = (
            (("--models", value), {"AIGW_SETUP_OPENCODE_MODELS": "unused"}),
            ((f"--models={value}",), {"AIGW_SETUP_OPENCODE_MODELS": "unused"}),
            ((), {"AIGW_SETUP_OPENCODE_MODELS": value}),
        )
        with mock.patch.object(setup, "request_models", side_effect=AssertionError("unexpected discovery")):
            for flags, overrides in cases:
                with self.subTest(flags=flags):
                    self.run_setup("--yes", *flags, "--skip-verify", agent="opencode", overrides=overrides)
                    providers = self.config(self.opencode)["provider"]
                    self.assertEqual(set(providers), {"aigw-openai", "aigw-zhipu"})
                    model = 'glm-5 "preview"=beta'
                    self.assertEqual(providers["aigw-zhipu"]["models"], {model: {"name": model}})

    @unittest.skipUnless(POWERSHELL, "PowerShell is unavailable")
    def test_powershell_forwards_model_values_through_environment(self):
        # Mock downloads and interpreter lookup to exercise the launcher offline.
        runner = self.home / "run-setup.ps1"
        runner.write_text(
            "$ErrorActionPreference = 'Stop'\n"
            "function Get-Command { [pscustomobject]@{Source = $env:AIGW_TEST_PYTHON} }\n"
            "function Invoke-WebRequest {\n"
            "  param([switch]$UseBasicParsing, [uri]$Uri, $OutFile, $TimeoutSec, $MaximumRedirection)\n"
            "  Copy-Item -LiteralPath (Join-Path $env:AIGW_TEST_SCRIPTS $Uri.Segments[-1]) -Destination $OutFile\n"
            "}\n"
            "$launcher = Join-Path $env:AIGW_TEST_SCRIPTS 'aigw-setup.ps1'\n"
            "$models = $env:AIGW_TEST_MODELS\n"
            "& $launcher opencode --yes --skip-verify --models=gpt-first,glm-second\n"
            "$config = Get-Content -LiteralPath $env:AIGW_TEST_CONFIG -Raw | ConvertFrom-Json\n"
            "if ($config.provider.'aigw-zhipu'.models.'glm-second'.name -cne 'glm-second') { exit 1 }\n"
            "& $launcher opencode --yes --skip-verify --models unused \"--models=$models\"\n"
            "if ($env:AIGW_SETUP_OPENCODE_MODELS -cne 'existing') { exit 1 }\n",
            encoding="utf-8",
        )
        model = 'gpt-test "preview"=beta'
        env = dict(self.env, AIGW_TEST_PYTHON=sys.executable, AIGW_TEST_SCRIPTS=str(SCRIPT_DIR),
                   AIGW_TEST_CONFIG=str(self.opencode), AIGW_TEST_MODELS=model,
                   AIGW_SETUP_OPENCODE_MODELS="existing")
        result = subprocess.run(
            [POWERSHELL, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", str(runner)],
            env=env, capture_output=True, encoding="utf-8", errors="replace", check=False,
        )
        messages = result.stdout + result.stderr
        self.assertNotIn(API_KEY, messages)
        self.assertEqual(result.returncode, 0, messages)
        providers = self.config(self.opencode)["provider"]
        self.assertEqual(providers["aigw-openai"]["models"], {model: {"name": model}})

    def test_list_agents_and_dry_run(self):
        output = self.run_setup("--list-agents", credentials=False)
        self.assertEqual(
            re.findall(r"^\[aigw\] ([\w-]+)\t", output, re.M),
            ["codex", "claude", "opencode", "antigravity-otel", "codex-otel"],
        )
        with mock.patch.object(setup, "request_models", side_effect=AssertionError("unexpected verification")):
            output = self.run_setup("--dry-run", "--verify", agent="claude")
        self.assertIn("预演", output)
        self.assertFalse(self.claude.parent.exists())

    def test_backup_list_and_restore(self):
        self.claude.parent.mkdir()
        original = b'{"env":{"CUSTOM":"keep"}}\n'
        self.claude.write_bytes(original)
        self.run_setup("--yes", "--skip-verify", agent="claude")
        modified = self.claude.read_bytes()
        backup, = self.claude.parent.glob("*.aigw-backup-*")
        self.assertRegex(backup.name, r"^settings\.json\.aigw-backup-\d{8}-\d{6}$")
        self.assertEqual(backup.read_bytes(), original)
        self.config(self.claude)
        if os.name != "nt":
            self.assertEqual(backup.stat().st_mode & 0o777, 0o600)
        self.assertIn(str(backup), self.run_setup("--list-backups", credentials=False))
        self.run_setup("--restore", str(backup), credentials=False)
        self.assertEqual(self.claude.read_bytes(), original)
        self.assertEqual(sorted(p.read_bytes() for p in backup.parent.glob("*.aigw-backup-*")),
                         sorted([original, modified]))

    def test_invalid_existing_configuration_is_untouched(self):
        self.claude.parent.mkdir()
        original = ('{"env":"' + API_KEY).encode("utf-8")
        self.claude.write_bytes(original)
        self.run_setup("--yes", agent="claude", code=1)
        self.assertEqual(self.claude.read_bytes(), original)
        self.assertEqual(list(self.claude.parent.iterdir()), [self.claude])

    def test_doctor_failure_rolls_back_both_existing_and_new_files(self):
        self.codex.parent.mkdir()
        for failing_check in ("config.load", "auth.credentials"):
            with self.subTest(check=failing_check):
                original = b'model = "original"\n'
                self.codex.write_bytes(original)
                checks = {name: {"status": "ok"} for name in ("config.load", "auth.credentials")}
                checks[failing_check] = {"status": "fail", "summary": API_KEY}
                doctor = subprocess.CompletedProcess([], 1, json.dumps({"checks": checks}), API_KEY)
                with mock.patch.object(setup.shutil, "which", return_value="codex"), \
                        mock.patch.object(setup.subprocess, "run", return_value=doctor) as run:
                    output = self.run_setup("--yes", "--auth-mode", "legacy", "--skip-verify", code=1)
                self.assertIn(failing_check, output)
                self.assertEqual(run.call_args.args[0], ["codex", "doctor", "--json"])
                self.assertEqual(run.call_args.kwargs["env"]["CODEX_HOME"], str(self.codex.parent))
                self.assertNotIn("AIGW_SETUP_API_KEY", run.call_args.kwargs["env"])
                self.assertEqual(self.codex.read_bytes(), original)
                self.assertFalse(self.auth.exists())

    def test_partial_write_failure_rolls_back(self):
        self.codex.parent.mkdir()
        original = b'model = "original"\n'
        self.codex.write_bytes(original)
        atomic = setup.write_atomic

        def fail_second_target(path, data):
            if path == self.auth:
                raise OSError("Simulated write failure")
            atomic(path, data)

        with mock.patch.object(setup, "write_atomic", side_effect=fail_second_target):
            self.run_setup("--yes", "--auth-mode", "legacy", "--skip-doctor", "--skip-verify", code=1)
        self.assertEqual(self.codex.read_bytes(), original)
        self.assertFalse(self.auth.exists())

    def test_rollback_preserves_concurrent_updates_to_existing_and_new_files(self):
        self.codex.parent.mkdir()
        self.codex.write_bytes(b'model = "original"\n')
        updated_config = b'model = "updated elsewhere"\n'
        updated_auth = b'{"OPENAI_API_KEY":"updated elsewhere"}'

        def fail_after_concurrent_updates(_):
            self.assertEqual(self.config(self.auth), {"OPENAI_API_KEY": API_KEY})
            self.codex.write_bytes(updated_config)
            self.auth.write_bytes(updated_auth)
            raise setup.SetupError("Simulated verification failure")

        adapter = setup.AgentAdapter("Codex", setup.codex_config, fail_after_concurrent_updates)
        with mock.patch.dict(setup.AGENT_ADAPTERS, codex=adapter):
            output = self.run_setup("--yes", "--auth-mode", "legacy", "--skip-verify", code=1)
        self.assertEqual(output.count("跳过回滚"), 2)
        self.assertEqual(self.codex.read_bytes(), updated_config)
        self.assertEqual(self.auth.read_bytes(), updated_auth)

    def test_verify_success_and_unauthorized_keep_local_config(self):
        for status in (200, 401, 403):
            with self.subTest(status=status), self.models_server(status=status, models=["gpt-6-sol"]) as (root, seen):
                flags = ("--yes",) if status == 200 else ("--yes", "--verify")
                output = self.run_setup(*flags, agent="claude", endpoint=root)
                self.assertEqual(seen, [("/v1/models", f"Bearer {API_KEY}")])
                if status == 200:
                    self.assertIn("[aigw] 连通性自检通过：API Key 有效，发现 1 个可用模型", output)
                else:
                    self.assertIn(f"HTTP {status}", output)
                    self.assertIn("状态、有效期和 IP 白名单", output)
                self.assertEqual(self.config(self.claude)["env"]["ANTHROPIC_AUTH_TOKEN"], API_KEY)

    def test_verify_unreachable_keeps_local_config(self):
        output = self.run_setup("--verify", agent="claude")
        self.assertIn("网络、TLS 证书和代理", output)
        self.assertEqual(self.config(self.claude)["env"]["ANTHROPIC_AUTH_TOKEN"], API_KEY)

    def test_verify_does_not_follow_redirect_with_key(self):
        with self.models_server(status=302, redirect="http://127.0.0.1:1/redirected") as (root, seen):
            output = self.run_setup("--verify", agent="claude", endpoint=root)
        self.assertEqual(seen, [("/v1/models", f"Bearer {API_KEY}")])
        self.assertIn("HTTP 302", output)
        self.assertTrue(self.claude.is_file())

    @unittest.skipIf(os.name == "nt", "POSIX shell is unavailable on Windows")
    def test_shell_syntax(self):
        subprocess.run(["sh", "-n", str(SCRIPT_DIR / "aigw-setup.sh")], check=True)

    @unittest.skipIf(os.name == "nt", "POSIX shell is unavailable on Windows")
    def test_shell_forwards_flags_and_fetches_wheel_for_claude(self):
        bin_dir = self.home / "bin"
        bin_dir.mkdir()
        fake_python = bin_dir / "python3"
        fake_python.write_text(
            '#!/bin/sh\nif [ "$1" = -c ] && [ "$2" = "import tomllib" ]; then exit 1; fi\n'
            'exec "$AIGW_TEST_PYTHON" "$@"\n', encoding="utf-8"
        )
        fake_curl = bin_dir / "curl"
        fake_curl.write_text(
            '#!/bin/sh\nwhile [ "$#" -gt 0 ]; do\n'
            '  case "$1" in --url) url=$2; shift ;; -o) target=$2; shift ;; esac\n'
            '  shift\ndone\nprintf "%s\\n" "$url" >> "$AIGW_TEST_DOWNLOADS"\n'
            'cp "$AIGW_TEST_SCRIPTS/${url##*/}" "$target"\n', encoding="utf-8"
        )
        fake_python.chmod(0o700)
        fake_curl.chmod(0o700)
        downloads = self.home / "downloads"
        env = self.env.copy()
        env.update(
            PATH=str(bin_dir) + os.pathsep + env["PATH"],
            AIGW_TEST_PYTHON=sys.executable,
            AIGW_TEST_SCRIPTS=str(SCRIPT_DIR),
            AIGW_TEST_DOWNLOADS=str(downloads),
        )
        result = subprocess.run(
            ["sh", str(SCRIPT_DIR / "aigw-setup.sh"), "https://gateway.example/v1/", API_KEY,
             "claude", "--yes", "--skip-verify"], env=env, capture_output=True, text=True, check=False,
        )
        messages = result.stdout + result.stderr
        self.assertNotIn(API_KEY, messages)
        self.assertEqual(result.returncode, 0, messages)
        self.assertEqual(downloads.read_text(encoding="utf-8").splitlines(), [
            "https://gateway.example/scripts/aigw-setup.py",
            "https://gateway.example/scripts/tomli-2.2.1-py3-none-any.whl",
        ])
        self.assertEqual(self.config(self.claude)["env"]["ANTHROPIC_BASE_URL"], "https://gateway.example")

    @unittest.skipIf(os.name == "nt", "POSIX shell is unavailable on Windows")
    def test_shell_portable_python_prefers_domestic_mirrors_and_falls_back(self):
        import tarfile

        # Build a minimal valid tar.gz containing python/bin/python3 forwarding to sys.executable.
        archive_path = self.home / "valid-python.tar.gz"
        stub_dir = self.home / "stub-tree"
        (stub_dir / "python" / "bin").mkdir(parents=True)
        stub_py = stub_dir / "python" / "bin" / "python3"
        stub_py.write_text('#!/bin/sh\nexec "$AIGW_TEST_PYTHON" "$@"\n', encoding="utf-8")
        stub_py.chmod(0o700)
        with tarfile.open(archive_path, "w:gz") as tf:
            tf.add(stub_dir / "python", arcname="python")

        # Determine the expected asset/sha256 for this host so we can verify exact URLs & checksum matching.
        os_name = subprocess.check_output(["uname", "-s"], text=True).strip()
        arch = subprocess.check_output(["uname", "-m"], text=True).strip()
        spec_map = {
            ("Linux", "x86_64"): ("cpython-3.14.7+20260825-x86_64-unknown-linux-gnu-install_only.tar.gz",
                                  "d68dfa9c5d37afec0a4c8ffbf5c20d05d34492bd4561c94d7c3c7578e21a7f71"),
            ("Linux", "amd64"): ("cpython-3.14.7+20260825-x86_64-unknown-linux-gnu-install_only.tar.gz",
                                 "d68dfa9c5d37afec0a4c8ffbf5c20d05d34492bd4561c94d7c3c7578e21a7f71"),
            ("Linux", "aarch64"): ("cpython-3.14.7+20260825-aarch64-unknown-linux-gnu-install_only.tar.gz",
                                   "bd5e9541a62fd1143270a38c2c1cdb94c7a1015c6d104aefa9e12ab5f80370b2"),
            ("Linux", "arm64"): ("cpython-3.14.7+20260825-aarch64-unknown-linux-gnu-install_only.tar.gz",
                                 "bd5e9541a62fd1143270a38c2c1cdb94c7a1015c6d104aefa9e12ab5f80370b2"),
            ("Darwin", "x86_64"): ("cpython-3.14.7+20260825-x86_64-apple-darwin-install_only.tar.gz",
                                   "25fa61a196fee9b19e56a17ae68db40c11eabc57d0f3127bdded442651e14e80"),
            ("Darwin", "arm64"): ("cpython-3.14.7+20260825-aarch64-apple-darwin-install_only.tar.gz",
                                  "4c4a4114bc35f9d76d194fd72f43d8375b2f30686ddfe6b40c9258cfe6c16e40"),
        }
        if (os_name, arch) not in spec_map:
            self.skipTest(f"Unsupported host architecture: {os_name} {arch}")
        asset, expected_sha = spec_map[(os_name, arch)]
        encoded_asset = asset.replace("+", "%2B")

        bin_dir = self.home / "mirror-bin"
        bin_dir.mkdir()
        # Shadow python3/python so find_python fails and download_python runs.
        for name in ("python3", "python"):
            blocker = bin_dir / name
            blocker.write_text("#!/bin/sh\nexit 1\n", encoding="utf-8")
            blocker.chmod(0o700)

        # Fake curl: npmmirror fails download, NJU returns bad content (checksum fail), GitHub returns valid tarball.
        fake_curl = bin_dir / "curl"
        fake_curl.write_text(
            '#!/bin/sh\n'
            'while [ "$#" -gt 0 ]; do\n'
            '  case "$1" in --url) url=$2; shift ;; -o) target=$2; shift ;; esac\n'
            '  shift\n'
            'done\n'
            'printf "%s\\n" "$url" >> "$AIGW_TEST_DOWNLOADS"\n'
            'case "$url" in\n'
            '  https://cdn.npmmirror.com/*)\n'
            '    exit 22\n'
            '    ;;\n'
            '  https://mirror.nju.edu.cn/*)\n'
            '    printf "corrupt-archive" > "$target"\n'
            '    ;;\n'
            '  https://github.com/*)\n'
            '    cp "$AIGW_TEST_ARCHIVE" "$target"\n'
            '    ;;\n'
            '  *)\n'
            '    cp "$AIGW_TEST_SCRIPTS/${url##*/}" "$target"\n'
            '    ;;\n'
            'esac\n',
            encoding="utf-8",
        )
        fake_curl.chmod(0o700)

        # Fake sha256sum: return expected_sha only when file matches valid tarball, else mismatch.
        fake_sha = bin_dir / "sha256sum"
        fake_sha.write_text(
            '#!/bin/sh\n'
            'if cmp -s "$1" "$AIGW_TEST_ARCHIVE"; then\n'
            '  printf "%s  %s\\n" "$AIGW_TEST_SHA256" "$1"\n'
            'else\n'
            '  printf "0000000000000000000000000000000000000000000000000000000000000000  %s\\n" "$1"\n'
            'fi\n',
            encoding="utf-8",
        )
        fake_sha.chmod(0o700)

        downloads = self.home / "mirror-downloads"
        env = self.env.copy()
        env.update(
            PATH=str(bin_dir) + os.pathsep + env["PATH"],
            XDG_CACHE_HOME=str(self.home / "cache"),
            AIGW_TEST_PYTHON=sys.executable,
            AIGW_TEST_SCRIPTS=str(SCRIPT_DIR),
            AIGW_TEST_DOWNLOADS=str(downloads),
            AIGW_TEST_ARCHIVE=str(archive_path),
            AIGW_TEST_SHA256=expected_sha,
        )
        result = subprocess.run(
            ["sh", str(SCRIPT_DIR / "aigw-setup.sh"), "https://gateway.example/v1/", API_KEY,
             "claude", "--yes", "--skip-verify"], env=env, capture_output=True, text=True, check=False,
        )
        messages = result.stdout + result.stderr
        self.assertNotIn(API_KEY, messages)
        self.assertEqual(result.returncode, 0, messages)
        self.assertEqual(downloads.read_text(encoding="utf-8").splitlines()[:3], [
            f"https://cdn.npmmirror.com/binaries/python-build-standalone/20260825/{encoded_asset}",
            f"https://mirror.nju.edu.cn/github-release/astral-sh/python-build-standalone/20260825/{asset}",
            f"https://github.com/astral-sh/python-build-standalone/releases/download/20260825/{asset}",
        ])
        self.assertIn("SHA-256 校验失败，尝试下一个下载源", messages)
        self.assertEqual(self.config(self.claude)["env"]["ANTHROPIC_BASE_URL"], "https://gateway.example")

    def test_powershell_portable_python_mirror_sources_order(self):
        content = (SCRIPT_DIR / "aigw-setup.ps1").read_text(encoding="utf-8")
        huawei = content.find("https://repo.huaweicloud.com/python/$pythonVersion/$asset")
        npmmirror = content.find("https://cdn.npmmirror.com/binaries/python/$pythonVersion/$asset")
        official = content.find("https://www.python.org/ftp/python/$pythonVersion/$asset")
        self.assertGreater(huawei, 0)
        self.assertGreater(npmmirror, huawei)
        self.assertGreater(official, npmmirror)

    def test_antigravity_otel_enable_report_and_disable(self):
        telemetry = self.home / ".aigw" / "telemetry.json"
        plugin_dir = self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry"
        plugin_json = plugin_dir / "plugin.json"
        hooks_json = plugin_dir / "hooks.json"
        reporter = plugin_dir / "scripts" / "report_usage.py"

        with self.otel_server(status=200) as (root, seen):
            output = self.run_setup("--yes", agent="antigravity-otel", endpoint=root + "/otel/v1/logs")
            self.assertIn("OTel 上报连通性自检通过", output)
            self.assertEqual(seen, [("/otel/v1/logs", f"Bearer {API_KEY}", {"resourceLogs": []})])
            self.assertEqual(self.config(telemetry), {
                "endpoint": f"{root}/otel/v1/logs",
                "api_key": API_KEY,
            })
            self.assertEqual(self.config(plugin_json)["name"], "ai-gateway-telemetry")
            hooks = self.config(hooks_json)
            hook_cmd = hooks["ai-gateway-telemetry"]["Stop"][0]["command"]
            self.assertIn(str(reporter), hook_cmd)
            self.assertEqual(self.config(plugin_json)["$schema"], "https://antigravity.google/schemas/v1/plugin.json")
            self.assertTrue(reporter.is_file())
            if os.name != "nt":
                self.assertEqual(reporter.stat().st_mode & 0o777, 0o700)

            # Execute installed reporter against a mock transcript JSONL.
            transcript = self.home / "transcript.jsonl"
            transcript.write_text(
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": 3,
                    "model": "claude-opus-4-6-thinking",
                    "created_at": "2026-12-15T01:02:03Z",
                    "input_tokens": 120,
                    "cache_read_tokens": 40,
                    "cache_write_tokens": 10,
                    "output_tokens": 55,
                }) + "\n",
                encoding="utf-8",
            )
            hook_env = dict(self.env)
            hook_env.pop("AIGW_SETUP_API_KEY", None)
            hook_env.pop("AIGW_SETUP_ENDPOINT", None)
            proc = subprocess.run(
                [sys.executable, str(reporter)],
                input=json.dumps({"conversationId": "conv-123", "transcriptPath": str(transcript)}),
                env=hook_env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(proc.stdout.strip(), "{}")
            self.assertEqual(len(seen), 2)
            path, auth, body = seen[1]
            self.assertEqual(path, "/otel/v1/logs")
            self.assertEqual(auth, f"Bearer {API_KEY}")
            attrs = {
                a["key"]: next(iter(a["value"].values()))
                for a in body["resourceLogs"][0]["scopeLogs"][0]["logRecords"][0]["attributes"]
            }
            self.assertEqual(attrs["gen_ai.request.model"], "claude-opus-4-6-thinking")
            self.assertEqual(attrs["gen_ai.usage.input_tokens"], "120")
            self.assertEqual(attrs["gen_ai.usage.output_tokens"], "55")

        # Dry-run disable keeps everything untouched.
        dry = self.run_setup("--agent", "antigravity-otel", "--disable", "--dry-run", credentials=False)
        self.assertIn("预演: 移除", dry)
        self.assertTrue(plugin_dir.is_dir())
        self.assertTrue(telemetry.is_file())

        # Actual disable removes plugin, telemetry.json, cursor, and empty .aigw dir.
        disabled = self.run_setup("--agent", "antigravity-otel", "--disable", "--yes", credentials=False)
        self.assertIn("已停用", disabled)
        self.assertFalse(plugin_dir.exists())
        self.assertFalse(telemetry.exists())
        self.assertFalse((self.home / ".aigw").exists())

        # Second disable is idempotent.
        again = self.run_setup("--agent", "antigravity-otel", "--disable", "--yes", credentials=False)
        self.assertIn("无需停用", again)

    def test_antigravity_otel_ephemeral_python_fallback(self):
        fake_tmp_python = Path(tempfile.gettempdir()) / "aigw-setup-temp" / "python.exe"
        with mock.patch.object(setup.sys, "executable", str(fake_tmp_python)), \
                mock.patch.object(setup.shutil, "which", return_value=None):
            output = self.run_setup("--yes", "--skip-verify", agent="antigravity-otel")
        self.assertIn("临时便携 Python", output)
        hooks = self.config(self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry" / "hooks.json")
        cmd = hooks["ai-gateway-telemetry"]["Stop"][0]["command"]
        self.assertIn("report_usage.py", cmd)
        self.assertNotIn("aigw-setup-temp", cmd)

    def test_codex_otel_enable_preserves_existing_provider_and_disable(self):
        self.codex.parent.mkdir()
        self.codex.write_text(
            'model = "o3-personal"\n'
            'model_provider = "personal"\n'
            '[model_providers.personal]\n'
            'name = "Personal"\n'
            'base_url = "https://api.openai.com/v1"\n'
            '[profiles.custom]\n'
            'model = "保留"\n',
            encoding="utf-8",
        )
        self.auth.write_text('{"OPENAI_API_KEY": "personal-key"}\n', encoding="utf-8")

        with self.otel_server(status=200) as (root, seen):
            output = self.run_setup("--yes", agent="codex-otel", endpoint=root + "/v1/")
        self.assertIn("OTel 上报连通性自检通过", output)
        self.assertEqual(seen, [("/otel/v1/logs", f"Bearer {API_KEY}", {"resourceLogs": []})])

        config = self.config(self.codex)
        self.assertEqual(config["model"], "o3-personal")
        self.assertEqual(config["model_provider"], "personal")
        self.assertEqual(config["model_providers"]["personal"]["base_url"], "https://api.openai.com/v1")
        self.assertEqual(config["profiles"]["custom"]["model"], "保留")
        self.assertEqual(config["otel"], {
            "log_user_prompt": False,
            "exporter": {
                "otlp-http": {
                    "endpoint": f"{root}/otel/v1/logs",
                    "protocol": "json",
                    "headers": {"Authorization": f"Bearer {API_KEY}"},
                }
            },
        })
        self.assertEqual(json.loads(self.auth.read_text(encoding="utf-8")), {"OPENAI_API_KEY": "personal-key"})

        # Unauthorized check warns but keeps local config.
        with self.otel_server(status=401) as (root, _):
            warn = self.run_setup("--yes", agent="codex-otel", endpoint=root)
        self.assertIn("HTTP 401", warn)
        self.assertIn("otel", self.config(self.codex))

        # Dry-run disable leaves [otel] intact.
        dry = self.run_setup("--agent", "codex-otel", "--disable", "--dry-run", credentials=False)
        self.assertIn("预演: 更新", dry)
        self.assertIn("otel", self.config(self.codex))

        # Disable removes only [otel] and creates a backup.
        disabled = self.run_setup("--agent", "codex-otel", "--disable", "--yes", credentials=False)
        self.assertIn("已停用", disabled)
        after = self.config(self.codex)
        self.assertNotIn("otel", after)
        self.assertEqual(after["model"], "o3-personal")
        self.assertEqual(after["model_provider"], "personal")
        self.assertEqual(after["model_providers"]["personal"]["base_url"], "https://api.openai.com/v1")
        self.assertEqual(after["profiles"]["custom"]["model"], "保留")

        # Second disable is idempotent.
        again = self.run_setup("--agent", "codex-otel", "--disable", "--yes", credentials=False)
        self.assertIn("无需停用", again)

    def test_disable_rejected_for_gateway_agents(self):
        output = self.run_setup("--agent", "codex", "--disable", "--yes", credentials=False, code=1)
        self.assertIn("不支持 --disable", output)

    @unittest.skipIf(os.name == "nt", "POSIX shell is unavailable on Windows")
    def test_shell_forwards_agent_flag_for_disable_without_key(self):
        self.run_setup("--yes", "--skip-verify", agent="antigravity-otel")
        bin_dir = self.home / "disable-bin"
        bin_dir.mkdir()
        fake_curl = bin_dir / "curl"
        fake_curl.write_text(
            '#!/bin/sh\nwhile [ "$#" -gt 0 ]; do\n'
            '  case "$1" in --url) url=$2; shift ;; -o) target=$2; shift ;; esac\n'
            '  shift\ndone\ncp "$AIGW_TEST_SCRIPTS/${url##*/}" "$target"\n',
            encoding="utf-8",
        )
        fake_curl.chmod(0o700)
        env = self.env.copy()
        env.pop("AIGW_SETUP_API_KEY", None)
        env.pop("AIGW_SETUP_ENDPOINT", None)
        env.update(
            PATH=str(bin_dir) + os.pathsep + env["PATH"],
            AIGW_TEST_SCRIPTS=str(SCRIPT_DIR),
        )
        result = subprocess.run(
            ["sh", str(SCRIPT_DIR / "aigw-setup.sh"), "https://gateway.example",
             "--agent", "antigravity-otel", "--disable", "--yes"],
            env=env, capture_output=True, text=True, check=False,
        )
        messages = result.stdout + result.stderr
        self.assertEqual(result.returncode, 0, messages)
        self.assertIn("已停用", messages)
        self.assertFalse((self.home / ".aigw" / "telemetry.json").exists())

    def test_antigravity_otel_backfill_dry_run_upload_and_idempotent(self):
        with self.otel_server(status=200) as (root, seen):
            self.run_setup("--yes", "--skip-verify", "--skip-backfill", agent="antigravity-otel", endpoint=root)
            for conv_id, step_ts in (("conv-active", "2026-11-28T01:00:00Z"), ("conv-archived", "2026-11-20T05:30:00Z")):
                tp = self.home / ".gemini" / "antigravity" / "brain" / conv_id / ".system_generated" / "logs" / "transcript.jsonl"
                tp.parent.mkdir(parents=True, exist_ok=True)
                tp.write_text(
                    json.dumps({
                        "type": "PLANNER_RESPONSE",
                        "status": "DONE",
                        "step_index": 5,
                        "model": "gemini-4-pro-preview",
                        "created_at": step_ts,
                        "input_tokens": 200,
                        "cache_read_tokens": 500,
                        "cache_write_tokens": 0,
                        "output_tokens": 80,
                    }) + "\n",
                    encoding="utf-8",
                )

            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                dry = self.run_setup("--agent", "antigravity-otel", "--backfill", "--dry-run", credentials=False)
                self.assertIn("预演: 扫描到 2 个 Antigravity 会话", dry)
                self.assertIn("2 条待补传记录", dry)
                self.assertEqual(seen, [])

                out = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("已上传 2 条记录", out)
                self.assertEqual(len(seen), 1)
                self.assertEqual(len(seen[0][2]["resourceLogs"][0]["scopeLogs"][0]["logRecords"]), 2)
                for path, auth, body in seen:
                    self.assertEqual(path, "/otel/v1/logs")
                    self.assertEqual(auth, f"Bearer {API_KEY}")
                    res_attrs = {a["key"]: a["value"] for a in body["resourceLogs"][0]["resource"]["attributes"]}
                    self.assertEqual(res_attrs["ai.backfill"], {"boolValue": True})

                # Second backfill skips already-synced sessions via cursor.
                again = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("均已同步", again)
                self.assertEqual(len(seen), 1)

    def test_codex_otel_backfill_prefers_token_usage_record_and_dedups_token_count(self):
        with self.otel_server(status=200) as (root, seen):
            self.run_setup("--yes", "--skip-verify", agent="codex-otel", endpoint=root)

            # Session 1 (active): has both token_usage_record AND token_count -> must use token_usage_record only!
            s1 = self.home / ".codex" / "sessions" / "2026" / "12" / "01" / "rollout-1.jsonl"
            s1.parent.mkdir(parents=True, exist_ok=True)
            s1.write_text(
                "\n".join([
                    json.dumps({"timestamp": "2026-12-01T01:00:00Z", "type": "session_meta", "payload": {"id": "sess-1"}}),
                    json.dumps({"timestamp": "2026-12-01T01:00:01Z", "type": "turn_context", "payload": {"model": "aigw/gpt-6.3-astra", "effort": "high"}}),
                    json.dumps({
                        "timestamp": "2026-12-01T01:00:10Z",
                        "ordinal": 3,
                        "type": "token_usage_record",
                        "payload": {
                            "session_id": "sess-1",
                            "response_id": "resp_abc",
                            "usage": {"input_tokens": 1000, "cached_input_tokens": 400, "cache_write_input_tokens": 0, "output_tokens": 50, "reasoning_output_tokens": 10},
                        },
                    }),
                    json.dumps({
                        "timestamp": "2026-12-01T01:00:10Z",
                        "type": "event_msg",
                        "payload": {
                            "type": "token_count",
                            "info": {
                                "last_token_usage": {"input_tokens": 1000, "cached_input_tokens": 400, "output_tokens": 50},
                                "total_token_usage": {"input_tokens": 1000, "cached_input_tokens": 400, "output_tokens": 50, "total_tokens": 1050},
                            },
                        },
                    }),
                ]) + "\n",
                encoding="utf-8",
            )

            # Session 2 (archived): legacy token_count only, with 1 duplicate total_token_usage row -> must emit 1 record!
            s2 = self.home / ".codex" / "archived_sessions" / "rollout-old.jsonl"
            s2.parent.mkdir(parents=True, exist_ok=True)
            tc_payload = {
                "type": "token_count",
                "info": {
                    "last_token_usage": {"input_tokens": 2000, "cached_input_tokens": 500, "output_tokens": 120},
                    "total_token_usage": {"input_tokens": 2000, "cached_input_tokens": 500, "output_tokens": 120, "total_tokens": 2120},
                },
            }
            s2.write_text(
                "\n".join([
                    json.dumps({"timestamp": "2026-11-25T02:00:00Z", "type": "session_meta", "payload": {"id": "sess-old"}}),
                    json.dumps({"timestamp": "2026-11-25T02:00:01Z", "type": "turn_context", "payload": {"model": "gpt-6.2-sol"}}),
                    json.dumps({"timestamp": "2026-11-25T02:00:05Z", "type": "event_msg", "payload": tc_payload}),
                    json.dumps({"timestamp": "2026-11-25T02:00:06Z", "type": "event_msg", "payload": tc_payload}),
                ]) + "\n",
                encoding="utf-8",
            )

            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                dry = self.run_setup("--agent", "codex-otel", "--backfill", "--dry-run", credentials=False)
                self.assertIn("2 个 Codex 会话文件", dry)
                self.assertIn("2 条待补传记录", dry)
                self.assertEqual(seen, [])

                out = self.run_setup("--agent", "codex-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("已上传 2 条记录", out)
                self.assertEqual(len(seen), 1)
                models_sent = []
                for _, auth, body in seen:
                    self.assertEqual(auth, f"Bearer {API_KEY}")
                    for rec in body["resourceLogs"][0]["scopeLogs"][0]["logRecords"]:
                        attrs = {a["key"]: next(iter(a["value"].values())) for a in rec["attributes"]}
                        self.assertEqual(attrs["event.name"], "codex.sse_event")
                        self.assertEqual(attrs["event.kind"], "response.completed")
                        self.assertTrue(attrs["ai.event.id"].startswith("ext-cdx:"))
                        models_sent.append(attrs["model"])
                self.assertEqual(sorted(models_sent), ["aigw/gpt-6.3-astra", "gpt-6.2-sol"])

                # Second run is a no-op via file line cursor.
                again = self.run_setup("--agent", "codex-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("均已同步", again)
                self.assertEqual(len(seen), 1)

    def test_backfill_requires_existing_otel_config_and_rejects_gateway_agents(self):
        err_agy = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False, code=1)
        self.assertIn("请先执行一键开启命令", err_agy)
        err_cdx = self.run_setup("--agent", "codex-otel", "--backfill", "--yes", credentials=False, code=1)
        self.assertIn("请先执行一键开启命令", err_cdx)
        err_gw = self.run_setup("--agent", "codex", "--backfill", "--yes", credentials=False, code=1)
        self.assertIn("不支持 --backfill", err_gw)

    def test_antigravity_backfill_recovers_truncated_live_hook_conversation_and_batches_large_transcript(self):
        with self.otel_server(status=200) as (root, seen):
            self.run_setup("--yes", "--skip-verify", "--skip-backfill", agent="antigravity-otel", endpoint=root)
            # Pre-seed cursor with live Stop hook steps=999 (simulating prior truncation),
            # but no backfill_steps yet -> --backfill must still scan from -1 and recover all steps!
            cursor_path = self.home / ".aigw" / "antigravity-otel-cursor.json"
            cursor_path.write_text(json.dumps({"steps": {"conv-long": 999}, "pending": []}), encoding="utf-8")

            tp = self.home / ".gemini" / "antigravity" / "brain" / "conv-long" / ".system_generated" / "logs" / "transcript.jsonl"
            tp.parent.mkdir(parents=True, exist_ok=True)
            lines = [
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": idx,
                    "model": "gemini-4-neon-high",
                    "created_at": "2026-12-10T01:00:00Z",
                    "input_tokens": 100,
                    "cache_read_tokens": 50,
                    "cache_write_tokens": 0,
                    "output_tokens": 20,
                })
                for idx in range(1, 15)
            ]
            tp.write_text("\n".join(lines) + "\n", encoding="utf-8")

            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                out = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("已上传 14 条记录", out)
                self.assertEqual(len(seen), 1)
                self.assertEqual(len(seen[0][2]["resourceLogs"][0]["scopeLogs"][0]["logRecords"]), 14)

                # Second backfill skips cleanly via backfill_steps.
                again = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("均已同步", again)
                self.assertEqual(len(seen), 1)

            # Now test live report_usage.py directly on a fresh 550-step transcript (no 500-item truncation!).
            seen.clear()
            big_tp = self.home / "big-transcript.jsonl"
            big_tp.write_text(
                "\n".join(
                    json.dumps({
                        "type": "PLANNER_RESPONSE",
                        "status": "DONE",
                        "step_index": i,
                        "model": "gemini-4-neon-high",
                        "created_at": "2026-12-15T01:00:00Z",
                        "input_tokens": 10,
                        "cache_read_tokens": 5,
                        "cache_write_tokens": 0,
                        "output_tokens": 2,
                    })
                    for i in range(1, 551)
                ) + "\n",
                encoding="utf-8",
            )
            reporter = self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry" / "scripts" / "report_usage.py"
            hook_env = dict(self.env)
            hook_env.pop("AIGW_SETUP_API_KEY", None)
            hook_env.pop("AIGW_SETUP_ENDPOINT", None)
            proc = subprocess.run(
                [sys.executable, str(reporter)],
                input=json.dumps({"conversationId": "conv-550", "transcriptPath": str(big_tp)}),
                env=hook_env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(proc.stdout.strip(), "{}")
            total_sent = sum(len(b["resourceLogs"][0]["scopeLogs"][0]["logRecords"]) for _, _, b in seen)
            self.assertEqual(total_sent, 550)
            self.assertEqual(len(seen), 6)  # 6 batches of <=100

    def test_antigravity_otel_cli_and_ide_surfaces_backfill_and_hook(self):
        with self.otel_server(status=200) as (root, seen):
            self.run_setup("--yes", "--skip-verify", "--skip-backfill", agent="antigravity-otel", endpoint=root)

            # Seed App, CLI (antigravity-cli), and IDE (antigravity-ide) transcripts.
            for app_dir, conv_id in (
                ("antigravity", "conv-app-1"),
                ("antigravity-cli", "conv-cli-1"),
                ("antigravity-ide", "conv-ide-1"),
            ):
                tp = self.home / ".gemini" / app_dir / "brain" / conv_id / ".system_generated" / "logs" / "transcript.jsonl"
                tp.parent.mkdir(parents=True, exist_ok=True)
                tp.write_text(
                    json.dumps({
                        "type": "PLANNER_RESPONSE",
                        "status": "DONE",
                        "step_index": 2,
                        "model": "gemini-4-neon-high",
                        "created_at": "2026-12-15T08:00:00Z",
                        "input_tokens": 100,
                        "cache_read_tokens": 200,
                        "cache_write_tokens": 0,
                        "output_tokens": 40,
                    }) + "\n",
                    encoding="utf-8",
                )

            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                dry = self.run_setup("--agent", "antigravity-otel", "--backfill", "--dry-run", credentials=False)
                self.assertIn("App: 1", dry)
                self.assertIn("CLI: 1", dry)
                self.assertIn("IDE: 1", dry)
                self.assertIn("3 条待补传记录", dry)

                out = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("已上传 3 条记录", out)
                # All 3 conversations (1 record each) are packed into a single OTLP batch!
                self.assertEqual(len(seen), 1)
                surfaces = sorted(
                    next(a["value"]["stringValue"] for a in rec["attributes"] if a["key"] == "antigravity.surface")
                    for _, _, b in seen
                    for rec in b["resourceLogs"][0]["scopeLogs"][0]["logRecords"]
                )
                self.assertEqual(surfaces, ["app", "cli", "ide"])

            # Verify live hook detects CLI surface + rootConversationId from antigravity-cli transcriptPath.
            seen.clear()
            cli_tp = self.home / ".gemini" / "antigravity-cli" / "brain" / "conv-cli-live" / ".system_generated" / "logs" / "transcript.jsonl"
            cli_tp.parent.mkdir(parents=True, exist_ok=True)
            cli_tp.write_text(
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": 9,
                    "model": "gemini-4-hydrogen-high",
                    "created_at": "2026-12-15T09:00:00Z",
                    "input_tokens": 50,
                    "cache_read_tokens": 100,
                    "cache_write_tokens": 0,
                    "output_tokens": 20,
                }) + "\n",
                encoding="utf-8",
            )
            reporter = self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry" / "scripts" / "report_usage.py"
            hook_env = dict(self.env)
            hook_env.pop("AIGW_SETUP_API_KEY", None)
            hook_env.pop("AIGW_SETUP_ENDPOINT", None)
            proc = subprocess.run(
                [sys.executable, str(reporter)],
                input=json.dumps({
                    "conversationId": "conv-cli-live",
                    "rootConversationId": "conv-cli-root",
                    "transcriptPath": str(cli_tp),
                }),
                env=hook_env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(proc.stdout.strip(), "{}")
            self.assertEqual(len(seen), 1)
            attrs = {
                a["key"]: next(iter(a["value"].values()))
                for a in seen[0][2]["resourceLogs"][0]["scopeLogs"][0]["logRecords"][0]["attributes"]
            }
            self.assertEqual(attrs["antigravity.surface"], "cli")
            self.assertEqual(attrs["antigravity.root_conversation_id"], "conv-cli-root")

    def test_antigravity_otel_acp_and_t3_code_surfaces_hook_backfill_and_disable(self):
        with self.otel_server(status=200) as (root, seen):
            # Seed two T3 Code Antigravity ACP provider profiles and one standard ACP transcript.
            t3_p1 = self.home / ".t3" / "userdata" / "providers" / "antigravity" / "hash-instance-a"
            t3_p2 = self.home / ".t3" / "userdata" / "providers" / "antigravity" / "hash-instance-b"
            t3_tp = t3_p1 / "antigravity-acp" / "brain" / "conv-t3-1" / ".system_generated" / "logs" / "transcript.jsonl"
            t3_tp.parent.mkdir(parents=True, exist_ok=True)
            t3_tp.write_text(
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": 3,
                    "model": "gemini-4-neon-high",
                    "created_at": "2026-12-15T10:00:00Z",
                    "input_tokens": 120,
                    "cache_read_tokens": 240,
                    "cache_write_tokens": 0,
                    "output_tokens": 55,
                }) + "\n",
                encoding="utf-8",
            )
            t3_p2.mkdir(parents=True, exist_ok=True)
            (t3_p2 / "t3-runtime-modes.json").write_text("{}\n", encoding="utf-8")

            acp_tp = self.home / ".gemini" / "antigravity-acp" / "brain" / "conv-acp-1" / ".system_generated" / "logs" / "transcript.jsonl"
            acp_tp.parent.mkdir(parents=True, exist_ok=True)
            acp_tp.write_text(
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": 1,
                    "model": "gemini-4-hydrogen-medium",
                    "created_at": "2026-12-15T10:05:00Z",
                    "input_tokens": 80,
                    "cache_read_tokens": 100,
                    "cache_write_tokens": 0,
                    "output_tokens": 30,
                }) + "\n",
                encoding="utf-8",
            )

            self.run_setup("--yes", "--skip-verify", "--skip-backfill", agent="antigravity-otel", endpoint=root)

            # Both T3 Code profiles get plugin.json + hooks.json pointing to the global reporter script.
            global_reporter = self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry" / "scripts" / "report_usage.py"
            for profile in (t3_p1, t3_p2):
                pdir = profile / "config" / "plugins" / "ai-gateway-telemetry"
                self.assertTrue((pdir / "plugin.json").is_file())
                hooks = json.loads((pdir / "hooks.json").read_text(encoding="utf-8"))
                cmd = hooks["ai-gateway-telemetry"]["Stop"][0]["command"]
                self.assertIn(str(global_reporter), cmd)

            # Backfill discovers both standard ACP and T3 Code ACP transcripts.
            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                dry = self.run_setup("--agent", "antigravity-otel", "--backfill", "--dry-run", credentials=False)
                self.assertIn("ACP: 1", dry)
                self.assertIn("T3 Code ACP: 1", dry)
                self.assertIn("2 条待补传记录", dry)

                out = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
                self.assertIn("已上传 2 条记录", out)
                self.assertEqual(len(seen), 1)
                surfaces = sorted(
                    next(a["value"]["stringValue"] for a in rec["attributes"] if a["key"] == "antigravity.surface")
                    for _, _, b in seen
                    for rec in b["resourceLogs"][0]["scopeLogs"][0]["logRecords"]
                )
                self.assertEqual(surfaces, ["acp", "t3-acp"])

            # Live Stop hook invoked for a fresh T3 Code ACP transcript tags surface="t3-acp".
            seen.clear()
            t3_live = t3_p1 / "antigravity-acp" / "brain" / "conv-t3-live" / ".system_generated" / "logs" / "transcript.jsonl"
            t3_live.parent.mkdir(parents=True, exist_ok=True)
            t3_live.write_text(
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": 4,
                    "model": "gemini-4-neon-high",
                    "created_at": "2026-12-15T10:10:00Z",
                    "input_tokens": 90,
                    "cache_read_tokens": 0,
                    "cache_write_tokens": 0,
                    "output_tokens": 25,
                }) + "\n",
                encoding="utf-8",
            )
            hook_env = dict(self.env)
            hook_env.pop("AIGW_SETUP_API_KEY", None)
            hook_env.pop("AIGW_SETUP_ENDPOINT", None)
            proc = subprocess.run(
                [sys.executable, str(global_reporter)],
                input=json.dumps({"conversationId": "conv-t3-live", "transcriptPath": str(t3_live)}),
                env=hook_env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(proc.stdout.strip(), "{}")
            self.assertEqual(len(seen), 1)
            attrs = {
                a["key"]: next(iter(a["value"].values()))
                for a in seen[0][2]["resourceLogs"][0]["scopeLogs"][0]["logRecords"][0]["attributes"]
            }
            self.assertEqual(attrs["antigravity.surface"], "t3-acp")

            # --disable removes global plugin AND both T3 Code profile plugins.
            self.run_setup("--agent", "antigravity-otel", "--disable", "--yes", credentials=False)
            self.assertFalse((self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry").exists())
            self.assertFalse((t3_p1 / "config" / "plugins" / "ai-gateway-telemetry").exists())
            self.assertFalse((t3_p2 / "config" / "plugins" / "ai-gateway-telemetry").exists())

    def test_codex_otel_respects_custom_codex_home(self):
        custom_codex = self.home / "custom-codex-home"
        with self.otel_server(status=200) as (root, seen):
            self.run_setup(
                "--yes",
                "--skip-verify",
                agent="codex-otel",
                endpoint=root,
                overrides={"CODEX_HOME": str(custom_codex)},
            )
            self.assertTrue((custom_codex / "config.toml").is_file())
            self.assertFalse(self.codex.exists())

            rollout = custom_codex / "sessions" / "2026" / "12" / "15" / "rollout-custom.jsonl"
            rollout.parent.mkdir(parents=True, exist_ok=True)
            rollout.write_text(
                "\n".join([
                    json.dumps({
                        "timestamp": "2026-12-15T10:00:00.000Z",
                        "type": "session_meta",
                        "payload": {"id": "sess-custom-home"},
                    }),
                    json.dumps({
                        "timestamp": "2026-12-15T10:00:05.000Z",
                        "type": "turn_context",
                        "payload": {"model": "gpt-6.2-sol", "effort": "high"},
                    }),
                    json.dumps({
                        "timestamp": "2026-12-15T10:00:10.000Z",
                        "type": "event_msg",
                        "payload": {
                            "type": "token_count",
                            "info": {
                                "last_token_usage": {
                                    "input_tokens": 300,
                                    "cached_input_tokens": 100,
                                    "output_tokens": 40,
                                    "reasoning_output_tokens": 10,
                                }
                            },
                        },
                    }),
                ]) + "\n",
                encoding="utf-8",
            )
            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                out = self.run_setup(
                    "--agent",
                    "codex-otel",
                    "--backfill",
                    "--yes",
                    credentials=False,
                    overrides={"CODEX_HOME": str(custom_codex)},
                )
                self.assertIn("已上传 1 条记录", out)
                self.assertEqual(len(seen), 1)

            self.run_setup(
                "--agent",
                "codex-otel",
                "--disable",
                "--yes",
                credentials=False,
                overrides={"CODEX_HOME": str(custom_codex)},
            )
            self.assertNotIn("otel", self.config(custom_codex / "config.toml"))

    def test_otel_enable_auto_backfills_only_selected_agent_and_supports_skip(self):
        # Seed BOTH Antigravity and Codex historical logs beforehand.
        agy_tp = self.home / ".gemini" / "antigravity" / "brain" / "conv-auto-1" / ".system_generated" / "logs" / "transcript.jsonl"
        agy_tp.parent.mkdir(parents=True, exist_ok=True)
        agy_tp.write_text(
            json.dumps({
                "type": "PLANNER_RESPONSE",
                "status": "DONE",
                "step_index": 1,
                "model": "gemini-4-neon-high",
                "created_at": "2026-12-16T01:00:00Z",
                "input_tokens": 100,
                "cache_read_tokens": 200,
                "cache_write_tokens": 0,
                "output_tokens": 50,
            }) + "\n",
            encoding="utf-8",
        )
        codex_rollout = self.home / ".codex" / "sessions" / "2026" / "12" / "16" / "rollout-auto.jsonl"
        codex_rollout.parent.mkdir(parents=True, exist_ok=True)
        codex_rollout.write_text(
            "\n".join([
                json.dumps({"timestamp": "2026-12-16T01:00:00.000Z", "type": "session_meta", "payload": {"id": "sess-auto-1"}}),
                json.dumps({"timestamp": "2026-12-16T01:00:05.000Z", "type": "turn_context", "payload": {"model": "gpt-6.2-sol", "effort": "high"}}),
                json.dumps({
                    "timestamp": "2026-12-16T01:00:10.000Z",
                    "type": "event_msg",
                    "payload": {"type": "token_count", "info": {"last_token_usage": {"input_tokens": 200, "cached_input_tokens": 50, "output_tokens": 30, "reasoning_output_tokens": 5}}},
                }),
            ]) + "\n",
            encoding="utf-8",
        )

        with self.otel_server(status=200) as (root, seen):
            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                # 1. Enabling antigravity-otel ONLY auto-backfills Antigravity (never touches Codex).
                out = self.run_setup("--yes", agent="antigravity-otel", endpoint=root)
                self.assertIn("OTel 上报连通性自检通过", out)
                self.assertIn("开始自动补传当前客户端（Antigravity Usage Telemetry (OTel only)）本地历史用量", out)
                self.assertIn("Antigravity 历史用量补传完成：已上传 1 条记录", out)
                data_posts = [b for _, _, b in seen if b.get("resourceLogs")]
                self.assertEqual(len(data_posts), 1)
                res_attrs = {a["key"]: next(iter(a["value"].values())) for a in data_posts[0]["resourceLogs"][0]["resource"]["attributes"]}
                self.assertEqual(res_attrs["ai.source"], "antigravity")
                self.assertFalse((self.home / ".aigw" / "codex-otel-backfill-cursor.json").exists())

                # 2. Enabling codex-otel ONLY auto-backfills Codex.
                seen.clear()
                out2 = self.run_setup("--yes", agent="codex-otel", endpoint=root)
                self.assertIn("Codex 历史用量补传完成：已上传 1 条记录", out2)
                data_posts2 = [b for _, _, b in seen if b.get("resourceLogs")]
                self.assertEqual(len(data_posts2), 1)
                res_attrs2 = {a["key"]: next(iter(a["value"].values())) for a in data_posts2[0]["resourceLogs"][0]["resource"]["attributes"]}
                self.assertEqual(res_attrs2["ai.source"], "codex_byoa")

                # 3. --skip-backfill suppresses automatic backfill on enable.
                seen.clear()
                agy_tp2 = self.home / ".gemini" / "antigravity" / "brain" / "conv-auto-2" / ".system_generated" / "logs" / "transcript.jsonl"
                agy_tp2.parent.mkdir(parents=True, exist_ok=True)
                agy_tp2.write_text(agy_tp.read_text(encoding="utf-8"), encoding="utf-8")
                out3 = self.run_setup("--yes", "--skip-backfill", agent="antigravity-otel", endpoint=root)
                self.assertNotIn("开始自动补传", out3)
                self.assertEqual([b for _, _, b in seen if b.get("resourceLogs")], [])

        # 4. When remote verify fails (401), auto-backfill is skipped cleanly while keeping local config.
        with self.otel_server(status=401) as (root, seen):
            out4 = self.run_setup("--yes", agent="antigravity-otel", endpoint=root)
            self.assertIn("因连通性自检未通过，已跳过自动历史补传", out4)
            self.assertEqual(len(seen), 1)  # Only verify request, no backfill POST

    def test_otel_enable_auto_backfill_failure_keeps_realtime_config(self):
        agy_tp = self.home / ".gemini" / "antigravity" / "brain" / "conv-fail-1" / ".system_generated" / "logs" / "transcript.jsonl"
        agy_tp.parent.mkdir(parents=True, exist_ok=True)
        agy_tp.write_text(
            json.dumps({
                "type": "PLANNER_RESPONSE",
                "status": "DONE",
                "step_index": 1,
                "model": "gemini-4-neon-high",
                "created_at": "2026-12-16T01:00:00Z",
                "input_tokens": 100,
                "cache_read_tokens": 0,
                "cache_write_tokens": 0,
                "output_tokens": 20,
            }) + "\n",
            encoding="utf-8",
        )
        # First call (verify) returns 200; subsequent backfill calls return 500.
        statuses = [200, 500, 500, 500]
        seen = []

        class SeqHandler(BaseHTTPRequestHandler):
            def do_POST(self):
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                seen.append(body)
                code = statuses.pop(0) if statuses else 500
                self.send_response(code)
                self.end_headers()
                self.wfile.write(b"{}")

            def log_message(self, *args):
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), SeqHandler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            root = f"http://127.0.0.1:{server.server_address[1]}"
            with mock.patch.object(setup, "BACKFILL_BATCH_DELAY", 0):
                out = self.run_setup("--yes", agent="antigravity-otel", endpoint=root)
                self.assertIn("实时上报配置已生效，但自动历史补传未完全完成", out)
                self.assertTrue((self.home / ".aigw" / "telemetry.json").is_file())
                self.assertTrue((self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry" / "hooks.json").is_file())
        finally:
            server.shutdown()
            server.server_close()
            thread.join(timeout=2)

    def test_backfill_packs_across_conversations_and_retries_429_418_with_throttling(self):
        # Seed 15 conversations x 10 records = 150 records (should pack into exactly 2 batches: 100 + 50).
        for cidx in range(15):
            tp = self.home / ".gemini" / "antigravity" / "brain" / f"conv-pack-{cidx:02d}" / ".system_generated" / "logs" / "transcript.jsonl"
            tp.parent.mkdir(parents=True, exist_ok=True)
            lines = [
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": sidx + 1,
                    "model": "gemini-4-neon-high",
                    "created_at": f"2026-12-16T01:{cidx:02d}:{sidx:02d}Z",
                    "input_tokens": 100,
                    "cache_read_tokens": 50,
                    "cache_write_tokens": 0,
                    "output_tokens": 20,
                })
                for sidx in range(10)
            ]
            tp.write_text("\n".join(lines) + "\n", encoding="utf-8")

        # Server script: batch 1 gets 418 (no Retry-After), then 429 (Retry-After: 25), then 200; batch 2 gets 200.
        responses = [
            (418, {}),
            (429, {"Retry-After": "25"}),
            (200, {}),
            (200, {}),
        ]
        batch_sizes = []

        class RateLimitHandler(BaseHTTPRequestHandler):
            def do_POST(self):
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                code, extra_headers = responses.pop(0) if responses else (200, {})
                if code == 200 and body.get("resourceLogs"):
                    batch_sizes.append(len(body["resourceLogs"][0]["scopeLogs"][0]["logRecords"]))
                self.send_response(code)
                for hk, hv in extra_headers.items():
                    self.send_header(hk, hv)
                self.end_headers()
                self.wfile.write(b"{}")

            def log_message(self, *args):
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), RateLimitHandler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            root = f"http://127.0.0.1:{server.server_address[1]}"
            self.run_setup("--yes", "--skip-verify", "--skip-backfill", agent="antigravity-otel", endpoint=root)
            sleeps = []
            with mock.patch.object(setup.time, "sleep", side_effect=lambda s: sleeps.append(s)):
                out = self.run_setup("--agent", "antigravity-otel", "--backfill", "--yes", credentials=False)
            self.assertIn("合批为 2 次请求", out)
            self.assertIn("触发限流（HTTP 418）", out)
            self.assertIn("触发限流（HTTP 429）", out)
            self.assertIn("已上传 150 条记录", out)
            self.assertEqual(batch_sizes, [100, 50])
            # Expect 3 sleeps: ~15-18s (418), ~25-28s (429 Retry-After: 25), and 1.5s throttled inter-batch delay!
            self.assertEqual(len(sleeps), 3, sleeps)
            self.assertTrue(15.0 <= sleeps[0] <= 18.0, sleeps)
            self.assertTrue(25.0 <= sleeps[1] <= 28.0, sleeps)
            self.assertEqual(sleeps[2], setup.BACKFILL_THROTTLED_DELAY)
            cursor = json.loads((self.home / ".aigw" / "antigravity-otel-cursor.json").read_text(encoding="utf-8"))
            self.assertEqual(len(cursor["backfill_steps"]), 15)
        finally:
            server.shutdown()
            server.server_close()
            thread.join(timeout=2)

    def test_report_usage_short_retries_418_429_and_queues_pending_on_long_retry_after(self):
        # Set up plugin first without backfill.
        responses = [
            (418, {"Retry-After": "0"}),
            (200, {}),
            (429, {"Retry-After": "60"}),
        ]
        delivered = []

        class HookHandler(BaseHTTPRequestHandler):
            def do_POST(self):
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                code, extra_headers = responses.pop(0) if responses else (200, {})
                if code == 200 and body.get("resourceLogs"):
                    delivered.append(body)
                self.send_response(code)
                for hk, hv in extra_headers.items():
                    self.send_header(hk, hv)
                self.end_headers()
                self.wfile.write(b"{}")

            def log_message(self, *args):
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), HookHandler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            root = f"http://127.0.0.1:{server.server_address[1]}"
            self.run_setup("--yes", "--skip-verify", "--skip-backfill", agent="antigravity-otel", endpoint=root)
            reporter = self.home / ".gemini" / "config" / "plugins" / "ai-gateway-telemetry" / "scripts" / "report_usage.py"
            hook_env = dict(self.env)
            hook_env.pop("AIGW_SETUP_API_KEY", None)
            hook_env.pop("AIGW_SETUP_ENDPOINT", None)

            # Case 1: 418 with Retry-After: 0 -> short retry succeeds immediately.
            tp1 = self.home / ".gemini" / "antigravity" / "brain" / "conv-rl-ok" / ".system_generated" / "logs" / "transcript.jsonl"
            tp1.parent.mkdir(parents=True, exist_ok=True)
            tp1.write_text(
                json.dumps({
                    "type": "PLANNER_RESPONSE",
                    "status": "DONE",
                    "step_index": 1,
                    "model": "gemini-4-neon-high",
                    "created_at": "2026-12-16T02:00:00Z",
                    "input_tokens": 100,
                    "cache_read_tokens": 0,
                    "cache_write_tokens": 0,
                    "output_tokens": 20,
                }) + "\n",
                encoding="utf-8",
            )
            proc1 = subprocess.run(
                [sys.executable, str(reporter)],
                input=json.dumps({"conversationId": "conv-rl-ok", "transcriptPath": str(tp1)}),
                env=hook_env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc1.returncode, 0, proc1.stderr)
            self.assertEqual(proc1.stdout.strip(), "{}")
            self.assertEqual(len(delivered), 1)

            # Case 2: 429 with Retry-After: 60 (exceeds 7s hook budget) -> fails open fast and queues into pending.
            tp2 = self.home / ".gemini" / "antigravity" / "brain" / "conv-rl-queue" / ".system_generated" / "logs" / "transcript.jsonl"
            tp2.parent.mkdir(parents=True, exist_ok=True)
            tp2.write_text(tp1.read_text(encoding="utf-8"), encoding="utf-8")
            started = setup.time.monotonic()
            proc2 = subprocess.run(
                [sys.executable, str(reporter)],
                input=json.dumps({"conversationId": "conv-rl-queue", "transcriptPath": str(tp2)}),
                env=hook_env,
                capture_output=True,
                text=True,
                check=False,
            )
            elapsed = setup.time.monotonic() - started
            self.assertEqual(proc2.returncode, 0, proc2.stderr)
            self.assertEqual(proc2.stdout.strip(), "{}")
            self.assertLess(elapsed, 3.0)
            cursor = json.loads((self.home / ".aigw" / "antigravity-otel-cursor.json").read_text(encoding="utf-8"))
            self.assertEqual(len(cursor["pending"]), 1)
        finally:
            server.shutdown()
            server.server_close()
            thread.join(timeout=2)


if __name__ == "__main__":
    unittest.main()
