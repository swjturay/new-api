#!/usr/bin/env python3
"""Configure local agents through an AIGW gateway on Python 3.8 or newer."""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import datetime as dt
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from typing import Any, Callable
import urllib.error
import urllib.request
from urllib.parse import urlsplit, urlunsplit


SCRIPT_VERSION = "2026.12.06"
TOMLI_WHEEL = "tomli-2.2.1-py3-none-any.whl"
TOMLI_SHA256 = "cb55c73c5f4408779d0cf3eef9f762b9c9f147a77de7b258bef0a5628adc85cc"
BACKUP_SUFFIX = re.compile(r"\.aigw-backup-\d{8}-\d{6}$")
CODEX_MODELS = ("gpt-6.2-sol", "gpt-6.1-sol", "gpt-6-sol", "gpt-5.6-terra", "gpt-5.4")


class SetupError(Exception):
    pass


def log(message: str, *, error: bool = False) -> None:
    # Paths can contain any user-supplied text. Never print raw exceptions,
    # remote response bodies, doctor output, or generated config values.
    key = os.environ.get("AIGW_SETUP_API_KEY", "").strip()
    if key:
        message = message.replace(key, "[redacted]")
    print(f"[aigw] {message}", file=sys.stderr if error else sys.stdout)


def config_home() -> Path:
    override = os.environ.get("AIGW_SETUP_CONFIG_DIR", "").strip()
    return Path(os.path.expandvars(override)).expanduser().absolute() if override else Path.home()


def gateway_root(endpoint: str) -> str:
    try:
        url = urlsplit(endpoint.strip())
        host = url.hostname
        port = url.port
    except ValueError:
        raise SetupError("AIGW_SETUP_ENDPOINT 不是有效的网关 URL") from None
    if (url.scheme not in {"http", "https"} or not host or url.username is not None
            or url.query or url.fragment or port == 0 or any(c.isspace() for c in url.netloc)):
        raise SetupError("AIGW_SETUP_ENDPOINT 必须是无凭据、查询或片段的网关 URL")
    if url.scheme == "http" and host != "localhost":
        try:
            loopback = ipaddress.ip_address(host).is_loopback
        except ValueError:
            loopback = False
        if not loopback:
            raise SetupError("非回环网关必须使用 HTTPS")
    path = re.sub(r"/v1(?:beta)?$", "", url.path.rstrip("/"))
    return urlunsplit((url.scheme, url.netloc, path, "", ""))


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        # urllib would otherwise reuse the Authorization header on redirects.
        return None


class SetupArgumentParser(argparse.ArgumentParser):
    def error(self, message: str) -> None:
        self.print_usage(sys.stderr)
        log(f"错误: {message}", error=True)
        self.exit(2)


def request_models(root: str, key: str, timeout: int) -> list[str]:
    request = urllib.request.Request(
        f"{root}/v1/models",
        headers={"Accept": "application/json", "Authorization": f"Bearer {key}"},
    )
    with urllib.request.build_opener(NoRedirect()).open(request, timeout=timeout) as response:
        if response.status != 200:
            raise ValueError("Unexpected status")
        payload = json.load(response)
    data = payload.get("data") if isinstance(payload, dict) else None
    if not isinstance(data, list):
        raise ValueError("Invalid models response")
    return list(dict.fromkeys(
        model["id"] for model in data
        if isinstance(model, dict) and isinstance(model.get("id"), str) and model["id"]
    ))


def discover_models(setup: Setup) -> list[str]:
    try:
        return request_models(setup.root, setup.key, timeout=3)
    except (OSError, ValueError, http.client.HTTPException):
        return []


def verify_remote(setup: Setup) -> None:
    try:
        models = request_models(setup.root, setup.key, timeout=8)
    except urllib.error.HTTPError as exc:
        if exc.code in {401, 403}:
            log(f"警告: 连通性自检收到 HTTP {exc.code}，请检查 API Key 状态、有效期和 IP 白名单")
        else:
            log(f"警告: 连通性自检收到 HTTP {exc.code}，请检查网关地址和服务状态")
    except (OSError, http.client.HTTPException):
        log("警告: 连通性自检无法连接网关，请检查网络、TLS 证书和代理设置")
    except ValueError:
        log("警告: 连通性自检收到无效的模型列表，请检查网关地址和服务状态")
    else:
        log(f"连通性自检通过：API Key 有效，发现 {len(models)} 个可用模型")


def reject_json_constant(value: str) -> None:
    raise ValueError("Non-JSON numeric constant")


def parse_config(path: Path, data: bytes) -> dict[str, Any]:
    if path.suffix == ".toml":
        try:
            import tomllib
        except ModuleNotFoundError:
            wheel = Path(__file__).with_name(TOMLI_WHEEL)
            if not wheel.is_file() or hashlib.sha256(wheel.read_bytes()).hexdigest() != TOMLI_SHA256:
                raise SetupError("缺少 TOML 解析库或 SHA-256 校验失败") from None
            sys.path.insert(0, str(wheel))
            try:
                import tomli as tomllib
            finally:
                sys.path.pop(0)
        load = tomllib.loads
    elif path.suffix == ".json":
        load = lambda text: json.loads(text, parse_constant=reject_json_constant)
    else:
        raise SetupError(f"不支持的配置文件类型: {path}")
    try:
        text = data.decode("utf-8")
        if text.startswith("\ufeff"):
            raise ValueError("UTF-8 BOM")
        value = load(text)
        if not isinstance(value, dict):
            raise ValueError("Expected a configuration object")
    except (ValueError, RecursionError):
        raise SetupError(f"配置文件不是有效的 {path.suffix[1:].upper()} UTF-8 对象: {path}") from None
    return value


def toml_string(value: str) -> str:
    return json.dumps(value, ensure_ascii=False).replace("\x7f", r"\u007f")


def toml_key(value: str) -> str:
    return value if re.fullmatch(r"[A-Za-z0-9_-]+", value) else toml_string(value)


def toml_value(value: Any) -> str:
    if isinstance(value, str):
        return toml_string(value)
    if isinstance(value, bool):
        return str(value).lower()
    if isinstance(value, (dt.datetime, dt.date, dt.time)):
        return value.isoformat()
    if isinstance(value, dict):
        return "{ " + ", ".join(f"{toml_key(k)} = {toml_value(v)}" for k, v in value.items()) + " }"
    if isinstance(value, list):
        return "[" + ", ".join(toml_value(item) for item in value) + "]"
    return repr(value)


def toml_sections(config: dict[str, Any], section: tuple[str, ...] = ()) -> list[str]:
    lines = []
    if section:
        lines.append("[" + ".".join(map(toml_key, section)) + "]")
    for key, value in config.items():
        if not isinstance(value, dict) or (section and key == "http_headers"):
            lines.append(f"{toml_key(key)} = {toml_value(value)}")
    for key, value in config.items():
        if isinstance(value, dict) and (not section or key != "http_headers"):
            if lines:
                lines.append("")
            lines.extend(toml_sections(value, (*section, key)))
    return lines


def json_config(value: dict[str, Any]) -> str:
    return json.dumps(value, ensure_ascii=False, indent=2, allow_nan=False) + "\n"


def object_field(value: dict[str, Any], key: str) -> dict[str, Any]:
    result = value.setdefault(key, {})
    if not isinstance(result, dict):
        raise SetupError(f"配置项 {key} 必须是对象")
    return result


@dataclass
class Setup:
    home: Path
    root: str
    key: str = field(repr=False)
    args: argparse.Namespace
    originals: dict[Path, bytes | None] = field(default_factory=dict, init=False, repr=False)

    def read(self, path: Path) -> dict[str, Any]:
        self.originals[path] = read_file(path)
        data = self.originals[path]
        return {} if data is None else parse_config(path, data)


@dataclass(frozen=True)
class AgentAdapter:
    name: str
    prepare: Callable[[Setup], dict[Path, str]]
    verify: Callable[[Setup], None] | None = None


def codex_config(setup: Setup) -> dict[Path, str]:
    auth_mode = setup.args.auth_mode or os.environ.get("AIGW_SETUP_CODEX_AUTH_MODE", "").strip() or "api-key"
    if auth_mode not in {"api-key", "legacy"}:
        raise SetupError("Codex 认证模式必须为 api-key 或 legacy")
    websocket = setup.args.websocket or os.environ.get("AIGW_SETUP_CODEX_WEBSOCKET", "").lower() == "true"
    path = setup.home / ".codex" / "config.toml"
    config = setup.read(path)
    providers = object_field(config, "model_providers")
    providers.pop("sub2api", None)
    provider = {
        "name": "OpenAI",
        "base_url": f"{setup.root}/v1",
        "wire_api": "responses",
        "supports_websockets": websocket,
        "supports_standalone_web_search": False,
        "requires_openai_auth": auth_mode == "legacy",
    }
    if auth_mode == "api-key":
        provider["experimental_bearer_token"] = setup.key
        provider["http_headers"] = {"x-openai-actor-authorization": "local-image-extension"}
    providers["OpenAI"] = provider

    available = discover_models(setup)
    selected = next((model for model in CODEX_MODELS if model in available), None)
    if selected is None and available:
        existing = config.get("model")
        if existing in available:
            selected = existing
        else:
            # The gateway's model list exposes IDs, so identify image models by name.
            selected = next(
                (model for model in available if not re.search(r"image|dall-e", model, re.IGNORECASE)),
                available[0],
            )
    config["model"] = selected if selected is not None else CODEX_MODELS[0]
    config["model_provider"] = "OpenAI"
    if websocket or "features" in config:
        features = object_field(config, "features")
        if websocket or "responses_websockets_v2" in features:
            features["responses_websockets_v2"] = websocket

    if auth_mode == "legacy":
        config["cli_auth_credentials_store"] = "file"
    targets = {path: "\n".join(toml_sections(config)) + "\n"}
    if auth_mode == "legacy":
        auth_path = path.with_name("auth.json")
        setup.read(auth_path)
        targets[auth_path] = json_config({"OPENAI_API_KEY": setup.key})
    return targets


def codex_doctor(setup: Setup) -> None:
    if setup.args.skip_doctor:
        return
    executable = shutil.which("codex")
    if not executable:
        log("警告: 未找到 codex，跳过本地 codex doctor 检查")
        return
    env = os.environ.copy()
    env.pop("AIGW_SETUP_API_KEY", None)
    env["CODEX_HOME"] = str(setup.home / ".codex")
    try:
        result = subprocess.run(
            [executable, "doctor", "--json"], env=env, capture_output=True,
            encoding="utf-8", timeout=60, check=False,
        )
        report = json.loads(result.stdout)
        checks = report.get("checks") if isinstance(report, dict) else None
        if isinstance(checks, list):
            checks = {entry.get("id"): entry for entry in checks if isinstance(entry, dict)}
    except (OSError, ValueError, subprocess.SubprocessError):
        raise SetupError("codex doctor 无法运行或返回无效报告") from None
    if not isinstance(checks, dict):
        raise SetupError("codex doctor 报告缺少检查结果")
    for name in ("config.load", "auth.credentials"):
        check = checks.get(name)
        status = check.get("status") if isinstance(check, dict) else None
        if status == "warning":
            log(f"警告: codex doctor 检查有警告: {name}")
        elif status not in ("ok", "pass", "healthy"):
            raise SetupError(f"codex doctor 检查失败: {name}")


def claude_config(setup: Setup) -> dict[Path, str]:
    path = setup.home / ".claude" / "settings.json"
    config = setup.read(path)
    object_field(config, "env").update(
        ANTHROPIC_BASE_URL=setup.root,
        ANTHROPIC_AUTH_TOKEN=setup.key,
        CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1",
    )
    return {path: json_config(config)}


OPENCODE_FAMILIES = {
    "anthropic": (("anthropic", "claude"), ("claude",), "@ai-sdk/anthropic"),
    "gemini": (("google", "gemini"), ("gemini",), "@ai-sdk/google"),
    "deepseek": (("deepseek",), ("deepseek",), "@ai-sdk/openai-compatible"),
    "zhipu": (("zhipu", "glm", "bigmodel"), ("glm-",), "@ai-sdk/openai-compatible"),
    "kimi": (("kimi", "moonshot", "moonshotai"), ("kimi-", "moonshot-"), "@ai-sdk/openai-compatible"),
    "minimax": (("minimax",), ("minimax", "abab"), "@ai-sdk/openai-compatible"),
    "grok": (("xai", "x-ai", "grok"), ("grok",), "@ai-sdk/openai-compatible"),
}


def opencode_provider(model: str) -> tuple[str, str]:
    name = model.lower()
    if name.startswith("models/"):
        name = name[len("models/"):]
    namespace, separator, model_name = name.partition("/")
    for family, (aliases, prefixes, package) in OPENCODE_FAMILIES.items():
        if (separator and namespace in aliases) or (model_name or namespace).startswith(prefixes):
            return family, package
    return "openai", "@ai-sdk/openai"


def opencode_config(setup: Setup) -> dict[Path, str]:
    path = setup.home / ".config" / "opencode" / "opencode.json"
    config = setup.read(path)
    providers = object_field(config, "provider")
    selection = setup.args.models
    if selection is None:
        selection = os.environ.get("AIGW_SETUP_OPENCODE_MODELS")
    models = discover_models(setup) if selection is None else [
        item.strip() for item in selection.split(",") if item.strip()
    ]
    if not models:
        raise SetupError("未发现 OpenCode 模型，请检查网关或使用 --models 指定模型")

    stale = set()
    gateway_urls = {f"{setup.root}/v1", f"{setup.root}/v1beta"}
    for provider_id, provider in providers.items():
        options = provider.get("options") if isinstance(provider, dict) else None
        url = options.get("baseURL") if isinstance(options, dict) else None
        if provider_id.startswith(("shared-ai-", "aigw-")) or (
                isinstance(url, str) and url.rstrip("/") in gateway_urls):
            stale.add(provider_id)
    for provider_id in stale:
        del providers[provider_id]

    references = {}
    for model in models:
        family, package = opencode_provider(model)
        provider_id = f"aigw-{family}"
        suffix = "v1beta" if family == "gemini" else "v1"
        provider = providers.setdefault(provider_id, {
            "npm": package,
            "name": f"AIGW {family}",
            "options": {"baseURL": f"{setup.root}/{suffix}", "apiKey": setup.key},
            "models": {},
        })
        provider["models"][model] = {"name": model}
        references[model] = f"{provider_id}/{model}"

    config["$schema"] = "https://opencode.ai/config.json"
    for key in ("model", "small_model"):
        reference = config.get(key)
        if isinstance(reference, str):
            provider, _, model = reference.partition("/")
            if provider in stale:
                if model in references:
                    config[key] = references[model]
                else:
                    del config[key]
    config.setdefault("model", references[models[0]])
    return {path: json_config(config)}


AGENT_ADAPTERS: dict[str, AgentAdapter] = {
    "codex": AgentAdapter("Unified Codex (CLI / App / IDE)", codex_config, codex_doctor),
    "claude": AgentAdapter("Claude Code", claude_config),
    "opencode": AgentAdapter("OpenCode", opencode_config),
}


def read_file(path: Path) -> bytes | None:
    try:
        return path.read_bytes()
    except FileNotFoundError:
        return None


def write_atomic(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as handle:
            temporary = Path(handle.name)
            if os.name != "nt":
                os.fchmod(handle.fileno(), 0o600)
            handle.write(data)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def backup_file(path: Path, data: bytes) -> Path:
    # Keep multiple runs in the same second from overwriting prior backups.
    stamp = dt.datetime.now()
    while True:
        backup = path.with_name(f"{path.name}.aigw-backup-{stamp:%Y%m%d-%H%M%S}")
        try:
            fd = os.open(backup, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        except FileExistsError:
            stamp += dt.timedelta(seconds=1)
            continue
        try:
            with os.fdopen(fd, "wb") as handle:
                handle.write(data)
        except OSError:
            backup.unlink(missing_ok=True)
            raise
        return backup


def apply_files(
    targets: dict[Path, str],
    originals: dict[Path, bytes | None],
    verify: Callable[[], None] | None = None,
) -> None:
    encoded = {path: content.encode("utf-8") for path, content in targets.items()}
    for path, data in encoded.items():
        parse_config(path, data)

    written = []
    try:
        for path in targets:
            original = originals[path]
            if read_file(path) != original:
                raise SetupError(f"配置在运行期间已更改，请重试: {path}")
            if original is not None:
                log(f"已备份 {backup_file(path, original)}")
        for path, data in encoded.items():
            write_atomic(path, data)
            written.append(path)
            actual = read_file(path)
            if actual is None or actual != data:
                raise SetupError(f"无法确认配置写入: {path}")
            parse_config(path, actual)
        if verify is not None:
            verify()
    except (Exception, KeyboardInterrupt):
        for path in reversed(written):
            try:
                if read_file(path) != encoded[path]:
                    log(f"警告: 配置在运行期间已更改，跳过回滚: {path}", error=True)
                    continue
                original = originals[path]
                if original is None:
                    path.unlink(missing_ok=True)
                else:
                    write_atomic(path, original)
                log(f"已回滚 {path}")
            except OSError:
                log(f"错误: 无法回滚 {path}，请检查配置备份", error=True)
        raise
    for path in targets:
        log(f"已写入 {path}")


def restore_backup(value: str, dry_run: bool) -> None:
    backup = Path(os.path.expandvars(value)).expanduser().absolute()
    original_name = BACKUP_SUFFIX.sub("", backup.name)
    if original_name == backup.name or not original_name or not backup.is_file():
        raise SetupError("请提供有效的 .aigw-backup-YYYYMMDD-HHMMSS 备份路径")
    path = backup.with_name(original_name)
    data = backup.read_bytes()
    parse_config(path, data)
    if dry_run:
        log(f"预演: 恢复 {path}")
        return
    apply_files({path: data.decode("utf-8")}, {path: read_file(path)})
    log(f"已恢复 {path}")


def parse_args() -> argparse.Namespace:
    parser = SetupArgumentParser(description="Configure local agents for AIGW", allow_abbrev=False)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--list-agents", action="store_true", help="list supported agent IDs")
    mode.add_argument("--list-backups", action="store_true", help="list backups under the config root")
    mode.add_argument("--restore", metavar="BACKUP_FILE", help="restore a configuration backup")
    parser.add_argument("--version", action="version", version=SCRIPT_VERSION)
    parser.add_argument("--yes", action="store_true", help="skip confirmation for existing files")
    parser.add_argument("--dry-run", action="store_true", help="validate without writing")
    parser.add_argument("--models", metavar="CSV", help="OpenCode model IDs, separated by commas")
    parser.add_argument("--auth-mode", choices=("api-key", "legacy"), help="Codex authentication mode")
    parser.add_argument("--websocket", action="store_true", help=argparse.SUPPRESS)
    parser.add_argument("--skip-doctor", action="store_true", help="skip local Codex verification")
    remote = parser.add_mutually_exclusive_group()
    remote.add_argument("--verify", dest="verify", action="store_true", help="check gateway connectivity (default)")
    remote.add_argument("--skip-verify", dest="verify", action="store_false", help="skip the post-write connectivity check")
    parser.set_defaults(verify=True)
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    try:
        if args.list_agents:
            for agent_id, adapter in AGENT_ADAPTERS.items():
                log(f"{agent_id}\t{adapter.name}")
            return 0
        if args.restore:
            restore_backup(args.restore, args.dry_run)
            return 0
        home = config_home()
        if args.list_backups:
            for path in sorted(home.rglob("*.aigw-backup-*")):
                if BACKUP_SUFFIX.search(path.name) and path.is_file():
                    log(str(path))
            return 0

        agent_id = os.environ.get("AIGW_SETUP_AGENT", "").strip().lower() or "codex"
        adapter = AGENT_ADAPTERS.get(agent_id)
        if adapter is None:
            raise SetupError("不支持的客户端，请使用 --list-agents 查看可用选项")
        key = os.environ.get("AIGW_SETUP_API_KEY", "").strip()
        if not key or any(not 33 <= ord(char) <= 126 for char in key):
            raise SetupError("缺少或无效的 AIGW_SETUP_API_KEY")
        setup = Setup(home, gateway_root(os.environ.get("AIGW_SETUP_ENDPOINT", "")), key, args)
        targets = adapter.prepare(setup)
        if args.dry_run:
            for path, text in targets.items():
                parse_config(path, text.encode("utf-8"))
                action = "更新" if setup.originals[path] is not None else "创建"
                log(f"预演: {action} {path}")
            return 0
        if any(setup.originals[path] is not None for path in targets) and not args.yes:
            log("将先备份并更新现有配置文件")
            for path in targets:
                log(str(path))
            if input("[aigw] 继续吗？[y/N] ").strip().lower() not in {"y", "yes"}:
                raise SetupError("已取消配置修改")
        verify = adapter.verify
        apply_files(targets, setup.originals, (lambda: verify(setup)) if verify else None)
        if args.verify:
            verify_remote(setup)
        log(f"{adapter.name} 配置完成，脚本版本 {SCRIPT_VERSION}")
        return 0
    except SetupError as exc:
        log(f"错误: {exc}", error=True)
    except (OSError, ValueError, EOFError, RecursionError):
        log("错误: 无法读取、生成或写入配置，请检查文件格式、路径和权限", error=True)
    except KeyboardInterrupt:
        log("已取消配置修改", error=True)
    return 1


if __name__ == "__main__":
    if os.name == "nt":
        for stream in (sys.stdout, sys.stderr):
            stream.reconfigure(encoding="utf-8", errors="replace")
    raise SystemExit(main())
