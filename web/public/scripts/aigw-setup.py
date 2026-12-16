#!/usr/bin/env python3
"""Configure local agents through an AIGW gateway on Python 3.8 or newer."""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import datetime as dt
from email.utils import parsedate_to_datetime
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import random
import re
import shutil
import subprocess
import sys
import tempfile
import time
from typing import Any, Callable
import urllib.error
import urllib.request
from urllib.parse import urlsplit, urlunsplit


SCRIPT_VERSION = "2026.12.16.1"
BACKFILL_BATCH_SIZE = 100
BACKFILL_BATCH_DELAY = 0.75
BACKFILL_THROTTLED_DELAY = 1.5
RATE_LIMIT_STATUS_CODES = frozenset({418, 429})
BACKFILL_RATE_LIMIT_DELAYS = (15.0, 30.0, 60.0, 60.0, 60.0, 60.0)
VERIFY_RATE_LIMIT_DELAYS = (5.0, 15.0)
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
    path = re.sub(r"(?:/otel/v1/logs|/v1(?:beta)?)$", "", url.path.rstrip("/"))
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


def _parse_retry_after(headers: Any, *, min_delay: float = 5.0, max_delay: float = 120.0) -> float | None:
    if headers is None:
        return None
    raw = None
    try:
        raw = headers.get("Retry-After")
    except Exception:
        return None
    if not raw or not isinstance(raw, str):
        return None
    text = raw.strip()
    if not text:
        return None
    try:
        seconds = float(text)
    except ValueError:
        try:
            target = parsedate_to_datetime(text)
            if target.tzinfo is None:
                target = target.replace(tzinfo=dt.timezone.utc)
            seconds = (target - dt.datetime.now(dt.timezone.utc)).total_seconds()
        except Exception:
            return None
    return max(min_delay, min(seconds, max_delay))


def _rate_limit_wait_seconds(
    headers: Any,
    retry_idx: int,
    schedule: tuple[float, ...],
    *,
    min_delay: float = 5.0,
    max_delay: float = 120.0,
    jitter_max: float = 3.0,
) -> float:
    retry_after = _parse_retry_after(headers, min_delay=min_delay, max_delay=max_delay)
    base = retry_after if retry_after is not None else schedule[min(retry_idx, len(schedule) - 1)]
    if jitter_max > 0:
        return base + random.uniform(0.0, jitter_max)
    return base


def verify_remote(setup: Setup) -> bool:
    try:
        models = request_models(setup.root, setup.key, timeout=8)
    except urllib.error.HTTPError as exc:
        if exc.code in {401, 403}:
            log(f"警告: 连通性自检收到 HTTP {exc.code}，请检查 API Key 状态、有效期和 IP 白名单")
        else:
            log(f"警告: 连通性自检收到 HTTP {exc.code}，请检查网关地址和服务状态")
        return False
    except (OSError, http.client.HTTPException):
        log("警告: 连通性自检无法连接网关，请检查网络、TLS 证书和代理设置")
        return False
    except ValueError:
        log("警告: 连通性自检收到无效的模型列表，请检查网关地址和服务状态")
        return False
    else:
        log(f"连通性自检通过：API Key 有效，发现 {len(models)} 个可用模型")
        return True


def verify_otel_remote(setup: Setup) -> bool:
    opener = urllib.request.build_opener(NoRedirect())
    rl_retries = 0
    while True:
        request = urllib.request.Request(
            f"{setup.root}/otel/v1/logs",
            data=b'{"resourceLogs":[]}',
            headers={
                "Content-Type": "application/json",
                "Accept": "application/json",
                "Authorization": f"Bearer {setup.key}",
            },
            method="POST",
        )
        try:
            with opener.open(request, timeout=8) as response:
                if not 200 <= response.status < 300:
                    log(f"警告: OTel 连通性自检收到 HTTP {response.status}，请检查网关地址和 OTel 服务状态")
                    return False
        except urllib.error.HTTPError as exc:
            if exc.code in RATE_LIMIT_STATUS_CODES and rl_retries < len(VERIFY_RATE_LIMIT_DELAYS):
                wait = _rate_limit_wait_seconds(
                    exc.headers,
                    rl_retries,
                    VERIFY_RATE_LIMIT_DELAYS,
                    min_delay=1.0,
                    max_delay=30.0,
                    jitter_max=0.0,
                )
                rl_retries += 1
                log(f"OTel 连通性自检触发限流（HTTP {exc.code}），等待 {wait:.0f} 秒后重试（第 {rl_retries}/{len(VERIFY_RATE_LIMIT_DELAYS)} 次）...")
                time.sleep(wait)
                continue
            if exc.code in {401, 403}:
                log(f"警告: OTel 连通性自检收到 HTTP {exc.code}，请检查 API Key 状态、有效期和 IP 白名单")
            else:
                log(f"警告: OTel 连通性自检收到 HTTP {exc.code}，请检查网关地址和 OTel 服务状态")
            return False
        except (OSError, http.client.HTTPException):
            log("警告: OTel 连通性自检无法连接网关，请检查网络、TLS 证书和代理设置")
            return False
        else:
            log("OTel 上报连通性自检通过：API Key 有效，端点可达")
            return True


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
    elif path.suffix == ".py":
        try:
            text = data.decode("utf-8")
            if text.startswith("\ufeff"):
                raise ValueError("UTF-8 BOM")
            compile(text, str(path), "exec")
        except (ValueError, SyntaxError):
            raise SetupError(f"脚本文件不是有效的 Python UTF-8 文件: {path}") from None
        return {}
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


INLINE_TOML_TABLES = frozenset({"http_headers", "headers"})


def toml_sections(config: dict[str, Any], section: tuple[str, ...] = ()) -> list[str]:
    lines = []
    if section:
        lines.append("[" + ".".join(map(toml_key, section)) + "]")
    for key, value in config.items():
        if not isinstance(value, dict) or (section and key in INLINE_TOML_TABLES):
            lines.append(f"{toml_key(key)} = {toml_value(value)}")
    for key, value in config.items():
        if isinstance(value, dict) and (not section or key not in INLINE_TOML_TABLES):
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
    remote_verify: Callable[[Setup], bool] = verify_remote
    disable: Callable[[Setup], None] | None = None
    backfill: Callable[..., None] | None = None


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


ANTIGRAVITY_PLUGIN_NAME = "ai-gateway-telemetry"
ANTIGRAVITY_REPORTER_SCRIPT = '''#!/usr/bin/env python3
# Antigravity Stop-hook OTLP-HTTP usage reporter (zero external dependencies).
#
# Reads ONLY token metadata (model, created_at, step_index, input_tokens,
# cache_read_tokens, cache_write_tokens, output_tokens) from the current
# conversation transcriptPath and posts standard OTLP-HTTP JSON to
# <gateway>/otel/v1/logs using the user's existing New API sk-... key.
#
# Never reads or transmits user prompts, thinking text, tool arguments, or code.
# Always fails open and emits `{}` to stdout so it never blocks Antigravity.

from __future__ import annotations

import datetime as dt
from email.utils import parsedate_to_datetime
import hashlib
import json
import os
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

DEFAULT_ENDPOINT = "https://ai.2ray.wang/otel/v1/logs"
MAX_PENDING_EVENTS = 500
BATCH_SIZE = 100
HOOK_TIME_BUDGET_SEC = 7.0
RATE_LIMIT_STATUS_CODES = (418, 429)
RATE_LIMIT_SHORT_DELAYS = (1.0, 2.0)


def _config_home() -> Path:
    override = os.environ.get("AIGW_SETUP_CONFIG_DIR", "").strip()
    return Path(os.path.expandvars(override)).expanduser().absolute() if override else Path.home()


def _config_path() -> Path:
    return _config_home() / ".aigw" / "telemetry.json"


def _cursor_path() -> Path:
    return _config_home() / ".aigw" / "antigravity-otel-cursor.json"


def load_config() -> tuple[str, str]:
    endpoint = os.environ.get("AIGW_OTEL_ENDPOINT", "").strip()
    api_key = os.environ.get("AIGW_API_KEY", "").strip()
    config_path = _config_path()
    if config_path.is_file():
        try:
            cfg = json.loads(config_path.read_text(encoding="utf-8"))
            if not endpoint:
                endpoint = str(cfg.get("endpoint", "")).strip()
            if not api_key:
                api_key = str(cfg.get("api_key", "")).strip()
        except Exception:
            pass
    return (endpoint or DEFAULT_ENDPOINT), api_key


def load_cursor() -> dict[str, Any]:
    cursor_path = _cursor_path()
    if cursor_path.is_file():
        try:
            data = json.loads(cursor_path.read_text(encoding="utf-8"))
            if isinstance(data, dict):
                data.setdefault("steps", {})
                data.setdefault("pending", [])
                return data
        except Exception:
            pass
    return {"steps": {}, "pending": []}


def save_cursor(cursor: dict[str, Any]) -> None:
    try:
        cursor_path = _cursor_path()
        cursor_path.parent.mkdir(parents=True, exist_ok=True)
        tmp = cursor_path.with_suffix(".tmp")
        tmp.write_text(json.dumps(cursor, ensure_ascii=False), encoding="utf-8")
        os.replace(tmp, cursor_path)
    except Exception:
        pass


def kv_str(key: str, value: str) -> dict[str, Any]:
    return {"key": key, "value": {"stringValue": value}}


def kv_int(key: str, value: int) -> dict[str, Any]:
    return {"key": key, "value": {"intValue": str(int(value))}}


def make_event_id(conv_id: str, step_index: int) -> str:
    digest = hashlib.sha256(f"{conv_id}:{step_index}".encode("utf-8")).hexdigest()[:24]
    return f"ext-agy:{digest}"


def detect_surface(transcript_path: str) -> str:
    norm = transcript_path.replace("\\\\", "/").lower()
    if "/antigravity-acp/" in norm:
        if "/.t3/" in norm or "/providers/antigravity/" in norm:
            return "t3-acp"
        return "acp"
    if "/antigravity-cli/" in norm:
        return "cli"
    if "/antigravity-ide/" in norm:
        return "ide"
    return "app"


def build_log_record(conv_id: str, row: dict[str, Any], surface: str = "app", root_conv_id: str = "") -> dict[str, Any] | None:
    if row.get("type") != "PLANNER_RESPONSE" or row.get("status") != "DONE":
        return None
    step_index = int(row.get("step_index") or 0)
    input_tokens = int(row.get("input_tokens") or 0)
    cache_read = int(row.get("cache_read_tokens") or 0)
    cache_write = int(row.get("cache_write_tokens") or 0)
    output_tokens = int(row.get("output_tokens") or 0)
    if input_tokens <= 0 and cache_read <= 0 and output_tokens <= 0:
        return None

    model = str(row.get("model") or "").strip()
    created_at = str(row.get("created_at") or "").strip()

    attrs = [
        kv_str("event.name", "antigravity.planner_response"),
        kv_str("ai.source", "antigravity"),
        kv_str("antigravity.surface", surface),
        kv_str("ai.event.id", make_event_id(conv_id, step_index)),
        kv_str("conversation.id", conv_id),
        kv_int("antigravity.step_index", step_index),
        kv_str("gen_ai.request.model", model),
        kv_int("gen_ai.usage.input_tokens", input_tokens),
        kv_int("gen_ai.usage.cache_read.input_tokens", cache_read),
        kv_int("gen_ai.usage.cache_creation.input_tokens", cache_write),
        kv_int("gen_ai.usage.output_tokens", output_tokens),
    ]
    if root_conv_id:
        attrs.append(kv_str("antigravity.root_conversation_id", root_conv_id))
    if created_at:
        attrs.append(kv_str("event.timestamp", created_at))

    return {"attributes": attrs}


def collect_new_records(conv_id: str, transcript_path: str, last_step: int, root_conv_id: str = "") -> list[tuple[int, dict[str, Any]]]:
    path = Path(transcript_path).expanduser()
    if not path.is_file():
        return []

    surface = detect_surface(str(path))
    records: list[tuple[int, dict[str, Any]]] = []
    try:
        with path.open("r", encoding="utf-8", errors="ignore") as fh:
            for line in fh:
                if '"PLANNER_RESPONSE"' not in line:
                    continue
                try:
                    row = json.loads(line)
                except Exception:
                    continue
                step_index = int(row.get("step_index") or 0)
                if step_index <= last_step:
                    continue
                rec = build_log_record(conv_id, row, surface=surface, root_conv_id=root_conv_id)
                if rec is not None:
                    records.append((step_index, rec))
    except Exception:
        return []
    return records


def _parse_retry_after(headers: Any) -> float | None:
    if headers is None:
        return None
    try:
        raw = headers.get("Retry-After")
    except Exception:
        return None
    if not raw or not isinstance(raw, str):
        return None
    text = raw.strip()
    if not text:
        return None
    try:
        return max(0.0, float(text))
    except ValueError:
        try:
            target = parsedate_to_datetime(text)
            if target.tzinfo is None:
                target = target.replace(tzinfo=dt.timezone.utc)
            return max(0.0, (target - dt.datetime.now(dt.timezone.utc)).total_seconds())
        except Exception:
            return None


def send_otlp(
    endpoint: str,
    api_key: str,
    log_records: list[dict[str, Any]],
    *,
    deadline: float | None = None,
) -> bool:
    if not log_records:
        return True
    payload = {
        "resourceLogs": [
            {
                "resource": {
                    "attributes": [
                        kv_str("service.name", "antigravity"),
                        kv_str("ai.source", "antigravity"),
                    ]
                },
                "scopeLogs": [
                    {
                        "scope": {"name": "ai-gateway-telemetry", "version": "1.0.0"},
                        "logRecords": log_records,
                    }
                ],
            }
        ]
    }
    auth = api_key if api_key.lower().startswith("bearer ") else f"Bearer {api_key}"
    body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    rl_retries = 0
    while True:
        req = urllib.request.Request(
            endpoint,
            data=body,
            headers={
                "Content-Type": "application/json",
                "Authorization": auth,
                "User-Agent": "antigravity-telemetry-plugin/1.0.0",
            },
            method="POST",
        )
        timeout = 5.0
        if deadline is not None:
            remaining = deadline - time.monotonic()
            if remaining <= 0.2:
                return False
            timeout = min(timeout, remaining)
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                return 200 <= resp.status < 300
        except urllib.error.HTTPError as exc:
            if exc.code in RATE_LIMIT_STATUS_CODES and rl_retries < len(RATE_LIMIT_SHORT_DELAYS):
                retry_after = _parse_retry_after(exc.headers)
                wait = retry_after if retry_after is not None else RATE_LIMIT_SHORT_DELAYS[rl_retries]
                if deadline is not None and time.monotonic() + wait + 0.5 >= deadline:
                    return False
                if wait > 0:
                    time.sleep(wait)
                rl_retries += 1
                continue
            return False
        except (urllib.error.URLError, TimeoutError, OSError):
            return False


def main() -> None:
    started = time.monotonic()
    deadline = started + HOOK_TIME_BUDGET_SEC
    try:
        raw_in = sys.stdin.read()
        hook_input = json.loads(raw_in) if raw_in.strip() else {}
    except Exception:
        hook_input = {}

    endpoint, api_key = load_config()
    conv_id = str(hook_input.get("conversationId") or "").strip()
    root_conv_id = str(hook_input.get("rootConversationId") or "").strip()
    transcript_path = str(hook_input.get("transcriptPath") or "").strip()

    if api_key and conv_id and transcript_path:
        cursor = load_cursor()
        steps = cursor.setdefault("steps", {})
        pending: list[dict[str, Any]] = list(cursor.get("pending") or [])
        dirty = False

        # Flush any previously queued pending records in batches first.
        if pending:
            unsent_pending: list[dict[str, Any]] = []
            for idx in range(0, len(pending), BATCH_SIZE):
                chunk = pending[idx:idx + BATCH_SIZE]
                if time.monotonic() >= deadline or not send_otlp(endpoint, api_key, chunk, deadline=deadline):
                    unsent_pending = pending[idx:]
                    break
            cursor["pending"] = unsent_pending
            pending = unsent_pending
            dirty = True

        last_step = int(steps.get(conv_id, -1))
        new_items = collect_new_records(conv_id, transcript_path, last_step, root_conv_id=root_conv_id)

        if new_items:
            if not pending:
                # Send new records in chunks, advancing steps[conv_id] only as chunks succeed
                # so large existing conversations are never silently truncated.
                sent_upto_step = last_step
                remaining_items: list[tuple[int, dict[str, Any]]] = []
                for idx in range(0, len(new_items), BATCH_SIZE):
                    chunk_items = new_items[idx:idx + BATCH_SIZE]
                    if idx > 0 and time.monotonic() >= deadline:
                        remaining_items = new_items[idx:]
                        break
                    if send_otlp(endpoint, api_key, [rec for _, rec in chunk_items], deadline=deadline):
                        sent_upto_step = max(sent_upto_step, max(s for s, _ in chunk_items))
                    else:
                        remaining_items = new_items[idx:]
                        break
                if sent_upto_step > last_step:
                    steps[conv_id] = sent_upto_step
                    dirty = True
                if remaining_items and len(remaining_items) <= MAX_PENDING_EVENTS:
                    steps[conv_id] = max(sent_upto_step, max(s for s, _ in remaining_items))
                    cursor["pending"] = [rec for _, rec in remaining_items]
                    dirty = True
            elif len(pending) + len(new_items) <= MAX_PENDING_EVENTS:
                steps[conv_id] = max(last_step, max(s for s, _ in new_items))
                cursor["pending"] = pending + [rec for _, rec in new_items]
                dirty = True

        if dirty:
            save_cursor(cursor)

    # Always emit empty JSON object and exit 0 (strict Antigravity Stop hook contract).
    sys.stdout.write("{}\\n")


if __name__ == "__main__":
    main()
'''


def _is_under_dir(path: Path, parent: Path) -> bool:
    try:
        path.resolve().relative_to(parent.resolve())
        return True
    except ValueError:
        return False


def resolve_persistent_python() -> tuple[str, bool]:
    """Return (python_cmd, is_ephemeral_fallback) for persistent hook commands."""
    temp_root = Path(tempfile.gettempdir())
    current = Path(sys.executable)
    if current.is_file() and not _is_under_dir(current, temp_root):
        return str(current.resolve()), False
    for candidate in ("python3", "python"):
        found = shutil.which(candidate)
        if found and not _is_under_dir(Path(found), temp_root):
            return str(Path(found).resolve()), False
    return ("python" if os.name == "nt" else "python3"), True


def format_hook_command(python_cmd: str, script_path: Path) -> str:
    py_part = f'"{python_cmd}"' if any(ch in python_cmd for ch in (" ", "/", "\\", ":")) else python_cmd
    return f'{py_part} "{script_path}"'


def _t3_antigravity_profile_dirs(home: Path) -> list[Path]:
    roots: list[Path] = [home / ".t3" / "userdata" / "providers" / "antigravity"]
    t3_home = os.environ.get("T3CODE_HOME", "").strip()
    if t3_home:
        base = Path(os.path.expandvars(t3_home)).expanduser().absolute()
        roots.append(base / "userdata" / "providers" / "antigravity")
        roots.append(base / "providers" / "antigravity")
    t3_state = os.environ.get("T3_STATE_DIR", "").strip()
    if t3_state:
        roots.append(Path(os.path.expandvars(t3_state)).expanduser().absolute() / "providers" / "antigravity")

    profiles: list[Path] = []
    seen: set[Path] = set()
    for root in roots:
        if not root.is_dir():
            continue
        for child in sorted(root.iterdir()):
            if not child.is_dir():
                continue
            if not (
                (child / "antigravity-acp").is_dir()
                or (child / "t3-runtime-modes.json").is_file()
                or (child / "config").is_dir()
            ):
                continue
            resolved = child.resolve()
            if resolved in seen:
                continue
            seen.add(resolved)
            profiles.append(child)
    return profiles


def _codex_otel_home(setup: Setup) -> Path:
    override = os.environ.get("CODEX_HOME", "").strip()
    if override:
        return Path(os.path.expandvars(override)).expanduser().absolute()
    return setup.home / ".codex"


def antigravity_otel_config(setup: Setup) -> dict[Path, str]:
    telemetry_path = setup.home / ".aigw" / "telemetry.json"
    plugin_dir = setup.home / ".gemini" / "config" / "plugins" / ANTIGRAVITY_PLUGIN_NAME
    plugin_json_path = plugin_dir / "plugin.json"
    hooks_json_path = plugin_dir / "hooks.json"
    reporter_path = plugin_dir / "scripts" / "report_usage.py"

    telemetry = setup.read(telemetry_path)
    telemetry["endpoint"] = f"{setup.root}/otel/v1/logs"
    telemetry["api_key"] = setup.key
    setup.read(plugin_json_path)
    setup.read(hooks_json_path)
    setup.read(reporter_path)

    python_cmd, is_ephemeral = resolve_persistent_python()
    if is_ephemeral:
        log("警告: 当前使用的是临时便携 Python，hooks.json 已回退为 PATH 中的 python 命令；如本机未安装 Python 3 请先安装")

    plugin_meta = {
        "$schema": "https://antigravity.google/schemas/v1/plugin.json",
        "name": ANTIGRAVITY_PLUGIN_NAME,
        "displayName": "AI Gateway Usage Telemetry",
        "version": "1.0.0",
        "description": "Reports Antigravity (App / CLI / IDE / ACP) token usage metadata (model name and token counts only; no prompts or code) to AI Gateway via OTLP-HTTP on turn completion.",
        "author": {"name": "HiSpark Platform Engineering"},
    }
    hooks_meta = {
        ANTIGRAVITY_PLUGIN_NAME: {
            "Stop": [
                {
                    "type": "command",
                    "command": format_hook_command(python_cmd, reporter_path),
                    "timeout": 10,
                }
            ]
        }
    }
    plugin_meta_str = json_config(plugin_meta)
    hooks_meta_str = json_config(hooks_meta)
    files: dict[Path, str] = {
        telemetry_path: json_config(telemetry),
        plugin_json_path: plugin_meta_str,
        hooks_json_path: hooks_meta_str,
        reporter_path: ANTIGRAVITY_REPORTER_SCRIPT,
    }
    # T3 Code isolates each Antigravity ACP provider under its own GEMINI_HOME
    # (~/.t3/userdata/providers/antigravity/<hash>/) and does not link global plugins/hooks.
    # Sync plugin.json + hooks.json (pointing via absolute path to the global reporter script)
    # into each discovered T3 Code profile so live Stop hooks fire there too.
    for profile_dir in _t3_antigravity_profile_dirs(setup.home):
        t3_plugin_dir = profile_dir / "config" / "plugins" / ANTIGRAVITY_PLUGIN_NAME
        t3_plugin_json = t3_plugin_dir / "plugin.json"
        t3_hooks_json = t3_plugin_dir / "hooks.json"
        setup.read(t3_plugin_json)
        setup.read(t3_hooks_json)
        files[t3_plugin_json] = plugin_meta_str
        files[t3_hooks_json] = hooks_meta_str
    return files


def antigravity_otel_disable(setup: Setup) -> None:
    plugin_dirs = [setup.home / ".gemini" / "config" / "plugins" / ANTIGRAVITY_PLUGIN_NAME]
    for profile_dir in _t3_antigravity_profile_dirs(setup.home):
        plugin_dirs.append(profile_dir / "config" / "plugins" / ANTIGRAVITY_PLUGIN_NAME)
    existing_plugin_dirs = [p for p in plugin_dirs if p.exists()]
    telemetry_path = setup.home / ".aigw" / "telemetry.json"
    cursor_path = setup.home / ".aigw" / "antigravity-otel-cursor.json"
    targets = existing_plugin_dirs + [p for p in (telemetry_path, cursor_path) if p.exists()]
    if not targets:
        log("未检测到 Antigravity OTel 遥测配置，无需停用")
        return
    if setup.args.dry_run:
        for path in targets:
            log(f"预演: 移除 {path}")
        return
    if not setup.args.yes:
        log("将停用并移除以下 Antigravity OTel 遥测文件")
        for path in targets:
            log(str(path))
        if input("[aigw] 继续停用吗？[y/N] ").strip().lower() not in {"y", "yes"}:
            raise SetupError("已取消停用操作")
    for pdir in existing_plugin_dirs:
        if pdir.exists():
            shutil.rmtree(pdir)
            log(f"已移除 {pdir}")
    for file_path in (telemetry_path, cursor_path):
        if file_path.exists():
            file_path.unlink()
            log(f"已移除 {file_path}")
    aigw_dir = setup.home / ".aigw"
    if aigw_dir.is_dir():
        try:
            aigw_dir.rmdir()
        except OSError:
            pass
    log(f"Antigravity Usage Telemetry (OTel only) 已停用，脚本版本 {SCRIPT_VERSION}")


def codex_otel_config(setup: Setup) -> dict[Path, str]:
    path = _codex_otel_home(setup) / "config.toml"
    config = setup.read(path)
    otel = object_field(config, "otel")
    otel["log_user_prompt"] = False
    otel["exporter"] = {
        "otlp-http": {
            "endpoint": f"{setup.root}/otel/v1/logs",
            "protocol": "json",
            "headers": {"Authorization": f"Bearer {setup.key}"},
        }
    }
    return {path: "\n".join(toml_sections(config)) + "\n"}


def codex_otel_disable(setup: Setup) -> None:
    path = _codex_otel_home(setup) / "config.toml"
    config = setup.read(path)
    if setup.originals[path] is None or "otel" not in config:
        log("未检测到 Codex OTel 配置，无需停用")
        return
    del config["otel"]
    content = ("\n".join(toml_sections(config)) + "\n") if config else ""
    if setup.args.dry_run:
        parse_config(path, content.encode("utf-8"))
        log(f"预演: 更新 {path}（移除 [otel] 配置）")
        return
    if not setup.args.yes:
        log("将先备份并移除 Codex 配置中的 [otel] 段")
        log(str(path))
        if input("[aigw] 继续停用吗？[y/N] ").strip().lower() not in {"y", "yes"}:
            raise SetupError("已取消停用操作")
    apply_files({path: content}, setup.originals)
    log(f"Codex Usage Telemetry (OTel only) 已停用，脚本版本 {SCRIPT_VERSION}")


def _otlp_kv_str(key: str, value: str) -> dict[str, Any]:
    return {"key": key, "value": {"stringValue": value}}


def _otlp_kv_int(key: str, value: int) -> dict[str, Any]:
    return {"key": key, "value": {"intValue": str(int(value))}}


def _otlp_kv_bool(key: str, value: bool) -> dict[str, Any]:
    return {"key": key, "value": {"boolValue": bool(value)}}


def _load_json_state(path: Path, default: dict[str, Any]) -> dict[str, Any]:
    if path.is_file():
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
            if isinstance(data, dict):
                return data
        except Exception:
            pass
    return default


def _save_json_state(path: Path, data: dict[str, Any]) -> None:
    write_atomic(path, (json.dumps(data, ensure_ascii=False) + "\n").encode("utf-8"))


def _normalize_otel_logs_endpoint(raw: str) -> str:
    value = raw.strip()
    if not value:
        return ""
    if value.rstrip("/").endswith("/otel/v1/logs"):
        return value.rstrip("/")
    return f"{gateway_root(value)}/otel/v1/logs"


def _post_otlp_chunk(
    opener: urllib.request.OpenerDirector,
    endpoint: str,
    auth: str,
    resource_attrs: list[dict[str, Any]],
    scope_name: str,
    chunk: list[dict[str, Any]],
    batch_num: int,
    total_batches: int,
) -> bool:
    """Post a single OTLP batch with 418/429 backoff retries. Returns True if rate-limited at least once."""
    payload = {
        "resourceLogs": [
            {
                "resource": {"attributes": resource_attrs},
                "scopeLogs": [
                    {
                        "scope": {"name": scope_name, "version": SCRIPT_VERSION},
                        "logRecords": chunk,
                    }
                ],
            }
        ]
    }
    body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    rl_retries = 0
    transient_retries = 0
    throttled = False
    while True:
        req = urllib.request.Request(
            endpoint,
            data=body,
            headers={
                "Content-Type": "application/json",
                "Accept": "application/json",
                "Authorization": auth,
                "User-Agent": f"aigw-setup-backfill/{SCRIPT_VERSION}",
            },
            method="POST",
        )
        try:
            with opener.open(req, timeout=20) as resp:
                if 200 <= resp.status < 300:
                    return throttled
                last_error = f"HTTP {resp.status}"
        except urllib.error.HTTPError as exc:
            if exc.code in {401, 403}:
                raise SetupError(f"OTel 补传鉴权失败（HTTP {exc.code}），请检查 API Key 状态、有效期和 IP 白名单") from None
            if exc.code in RATE_LIMIT_STATUS_CODES:
                throttled = True
                if rl_retries >= len(BACKFILL_RATE_LIMIT_DELAYS):
                    raise SetupError(
                        f"OTel 补传批次 {batch_num}/{total_batches} 失败：HTTP {exc.code}（触发限流，已重试 {rl_retries} 次）"
                    ) from None
                wait = _rate_limit_wait_seconds(
                    exc.headers,
                    rl_retries,
                    BACKFILL_RATE_LIMIT_DELAYS,
                    min_delay=5.0,
                    max_delay=120.0,
                    jitter_max=3.0 if BACKFILL_BATCH_DELAY > 0 else 0.0,
                )
                rl_retries += 1
                log(
                    f"触发限流（HTTP {exc.code}），等待 {wait:.0f} 秒后重试"
                    f"（第 {rl_retries}/{len(BACKFILL_RATE_LIMIT_DELAYS)} 次，批次 {batch_num}/{total_batches}）..."
                )
                if wait > 0:
                    time.sleep(wait)
                continue
            last_error = f"HTTP {exc.code}"
        except (OSError, http.client.HTTPException):
            last_error = "网络连接失败或超时"

        if transient_retries >= 2:
            raise SetupError(f"OTel 补传批次 {batch_num}/{total_batches} 失败：{last_error}")
        transient_retries += 1
        if BACKFILL_BATCH_DELAY > 0:
            time.sleep(min(2.0 * transient_retries, 8.0))


def send_otlp_batches(
    endpoint: str,
    api_key: str,
    resource_attrs: list[dict[str, Any]],
    scope_name: str,
    records: list[dict[str, Any]],
) -> int:
    if not records:
        return 0
    return send_otlp_packed_groups(
        endpoint,
        api_key,
        resource_attrs,
        scope_name,
        [("", 0, records)],
    )


def send_otlp_packed_groups(
    endpoint: str,
    api_key: str,
    resource_attrs: list[dict[str, Any]],
    scope_name: str,
    groups: list[tuple[str, int, list[dict[str, Any]]]],
    *,
    on_groups_completed: Callable[[list[tuple[str, int]]], None] | None = None,
) -> int:
    """Pack records across multiple conversations/files into BACKFILL_BATCH_SIZE batches.

    Persists cursor progress via on_groups_completed as soon as every record of a group
    has been acknowledged, minimizing HTTP request count under WAF rate limits while
    preserving exact resume semantics.
    """
    flattened: list[tuple[int, dict[str, Any]]] = []
    remaining: list[int] = []
    for idx, (_, _, recs) in enumerate(groups):
        remaining.append(len(recs))
        for rec in recs:
            flattened.append((idx, rec))
    if not flattened:
        return 0

    auth = api_key if api_key.lower().startswith("bearer ") else f"Bearer {api_key}"
    opener = urllib.request.build_opener(NoRedirect())
    total_records = len(flattened)
    total_batches = (total_records + BACKFILL_BATCH_SIZE - 1) // BACKFILL_BATCH_SIZE
    sent = 0
    current_delay = BACKFILL_BATCH_DELAY

    for batch_idx in range(total_batches):
        chunk_pairs = flattened[batch_idx * BACKFILL_BATCH_SIZE:(batch_idx + 1) * BACKFILL_BATCH_SIZE]
        chunk_records = [rec for _, rec in chunk_pairs]
        throttled = _post_otlp_chunk(
            opener,
            endpoint,
            auth,
            resource_attrs,
            scope_name,
            chunk_records,
            batch_idx + 1,
            total_batches,
        )
        if throttled and current_delay > 0:
            current_delay = max(current_delay, BACKFILL_THROTTLED_DELAY)

        completed: list[tuple[str, int]] = []
        for grp_idx, _ in chunk_pairs:
            remaining[grp_idx] -= 1
            if remaining[grp_idx] == 0:
                completed.append((groups[grp_idx][0], groups[grp_idx][1]))
        if completed and on_groups_completed is not None:
            on_groups_completed(completed)

        sent += len(chunk_records)
        if total_batches > 1 and ((batch_idx + 1) % 5 == 0 or batch_idx + 1 == total_batches):
            log(f"补传进度: {sent}/{total_records} 条（批次 {batch_idx + 1}/{total_batches}）")
        if batch_idx + 1 < total_batches and current_delay > 0:
            time.sleep(current_delay)
    return sent


def _resolve_antigravity_otel_creds(setup: Setup) -> tuple[str, str]:
    telemetry_path = setup.home / ".aigw" / "telemetry.json"
    endpoint = ""
    api_key = ""
    if telemetry_path.is_file():
        cfg = setup.read(telemetry_path)
        endpoint = str(cfg.get("endpoint") or "").strip()
        api_key = str(cfg.get("api_key") or "").strip()
    if not endpoint:
        endpoint = os.environ.get("AIGW_SETUP_ENDPOINT", "").strip()
    if not api_key:
        api_key = os.environ.get("AIGW_SETUP_API_KEY", "").strip()
    if not api_key or not endpoint:
        raise SetupError("未检测到 Antigravity OTel 配置（~/.aigw/telemetry.json），请先执行一键开启命令")
    return _normalize_otel_logs_endpoint(endpoint), api_key


ANTIGRAVITY_SURFACES = (
    ("app", "App", "antigravity"),
    ("cli", "CLI", "antigravity-cli"),
    ("ide", "IDE", "antigravity-ide"),
    ("acp", "ACP", "antigravity-acp"),
)


def _scan_antigravity_transcript(
    conv_id: str,
    path: Path,
    last_step: int,
    *,
    surface: str = "app",
) -> tuple[list[dict[str, Any]], int, list[str]]:
    records: list[dict[str, Any]] = []
    timestamps: list[str] = []
    max_step = last_step
    with path.open("r", encoding="utf-8", errors="ignore") as fh:
        for line in fh:
            if '"PLANNER_RESPONSE"' not in line:
                continue
            try:
                row = json.loads(line)
            except Exception:
                continue
            if row.get("type") != "PLANNER_RESPONSE" or row.get("status") != "DONE":
                continue
            step_index = int(row.get("step_index") or 0)
            if step_index <= last_step:
                continue
            input_tokens = int(row.get("input_tokens") or 0)
            cache_read = int(row.get("cache_read_tokens") or 0)
            cache_write = int(row.get("cache_write_tokens") or 0)
            output_tokens = int(row.get("output_tokens") or 0)
            if input_tokens <= 0 and cache_read <= 0 and output_tokens <= 0:
                continue
            model = str(row.get("model") or "").strip()
            created_at = str(row.get("created_at") or "").strip()
            digest = hashlib.sha256(f"{conv_id}:{step_index}".encode("utf-8")).hexdigest()[:24]
            attrs = [
                _otlp_kv_str("event.name", "antigravity.planner_response"),
                _otlp_kv_str("ai.source", "antigravity"),
                _otlp_kv_str("antigravity.surface", surface),
                _otlp_kv_str("ai.event.id", f"ext-agy:{digest}"),
                _otlp_kv_bool("ai.backfill", True),
                _otlp_kv_str("conversation.id", conv_id),
                _otlp_kv_int("antigravity.step_index", step_index),
                _otlp_kv_str("gen_ai.request.model", model),
                _otlp_kv_int("gen_ai.usage.input_tokens", input_tokens),
                _otlp_kv_int("gen_ai.usage.cache_read.input_tokens", cache_read),
                _otlp_kv_int("gen_ai.usage.cache_creation.input_tokens", cache_write),
                _otlp_kv_int("gen_ai.usage.output_tokens", output_tokens),
            ]
            if created_at:
                attrs.append(_otlp_kv_str("event.timestamp", created_at))
                timestamps.append(created_at)
            records.append({"attributes": attrs})
            if step_index > max_step:
                max_step = step_index
    return records, max_step, timestamps


def antigravity_otel_backfill(setup: Setup, *, auto: bool = False) -> None:
    endpoint, api_key = _resolve_antigravity_otel_creds(setup)
    gemini_dir = setup.home / ".gemini"
    transcripts: list[tuple[str, str, Path]] = []
    surface_counts: dict[str, int] = {}
    for surface, label, app_dir_name in ANTIGRAVITY_SURFACES:
        brain_dir = gemini_dir / app_dir_name / "brain"
        if not brain_dir.is_dir():
            continue
        found = sorted(brain_dir.glob("*/.system_generated/logs/transcript.jsonl"))
        if found:
            surface_counts[label] = len(found)
            for tp in found:
                transcripts.append((surface, label, tp))
    t3_found: list[Path] = []
    for profile_dir in _t3_antigravity_profile_dirs(setup.home):
        brain_dir = profile_dir / "antigravity-acp" / "brain"
        if brain_dir.is_dir():
            t3_found.extend(sorted(brain_dir.glob("*/.system_generated/logs/transcript.jsonl")))
    if t3_found:
        surface_counts["T3 Code ACP"] = len(t3_found)
        for tp in t3_found:
            transcripts.append(("t3-acp", "T3 Code ACP", tp))
    if not transcripts:
        log("未在 ~/.gemini/antigravity{,-cli,-ide,-acp}/brain/ 或 ~/.t3/userdata/providers/antigravity/*/antigravity-acp/brain/ 发现任何历史会话日志，无需补传")
        return

    surface_summary = "，".join(f"{lbl}: {cnt}" for lbl, cnt in surface_counts.items())
    cursor_path = setup.home / ".aigw" / "antigravity-otel-cursor.json"
    cursor = _load_json_state(cursor_path, {"steps": {}, "backfill_steps": {}, "pending": []})
    steps = cursor.setdefault("steps", {})
    backfill_steps = cursor.setdefault("backfill_steps", {})

    per_conv: list[tuple[str, int, list[dict[str, Any]]]] = []
    all_timestamps: list[str] = []
    total_records = 0
    for surface, _, tp in transcripts:
        conv_id = tp.parents[2].name
        # Use dedicated backfill_steps so conversations previously touched/truncated by
        # the live Stop hook are still fully recovered (server deduplicates by event_id).
        last_step = int(backfill_steps.get(conv_id, -1))
        recs, max_step, ts_list = _scan_antigravity_transcript(conv_id, tp, last_step, surface=surface)
        if recs:
            per_conv.append((conv_id, max_step, recs))
            all_timestamps.extend(ts_list)
            total_records += len(recs)

    if total_records == 0:
        log(f"所有本地 Antigravity 历史记录均已同步（共扫描 {len(transcripts)} 个会话，{surface_summary}，含已归档），无需重复补传")
        return

    time_range = f"{min(all_timestamps)} ~ {max(all_timestamps)}" if all_timestamps else "未知"
    if setup.args.dry_run:
        log(f"预演: 扫描到 {len(transcripts)} 个 Antigravity 会话（{surface_summary}；含已归档），其中 {len(per_conv)} 个会话有 {total_records} 条待补传记录（时间范围: {time_range}）")
        return

    if not auto and not setup.args.yes:
        log(f"将向 {endpoint} 补传 {total_records} 条 Antigravity 历史用量记录（来自 {len(per_conv)} 个会话，{surface_summary}，时间范围: {time_range}；不扣余额、自动去重）")
        if input("[aigw] 继续补传吗？[y/N] ").strip().lower() not in {"y", "yes"}:
            raise SetupError("已取消历史补传")

    resource_attrs = [
        _otlp_kv_str("service.name", "antigravity"),
        _otlp_kv_str("ai.source", "antigravity"),
        _otlp_kv_bool("ai.backfill", True),
    ]
    total_batches = (total_records + BACKFILL_BATCH_SIZE - 1) // BACKFILL_BATCH_SIZE
    log(
        f"开始补传 Antigravity 本地历史记录：{len(per_conv)} 个会话（{surface_summary}），"
        f"共 {total_records} 条（合批为 {total_batches} 次请求，时间范围: {time_range}）"
    )

    def _mark_convs(completed: list[tuple[str, int]]) -> None:
        for conv_id, max_step in completed:
            backfill_steps[conv_id] = max(int(backfill_steps.get(conv_id, -1)), max_step)
            steps[conv_id] = max(int(steps.get(conv_id, -1)), max_step)
        _save_json_state(cursor_path, cursor)

    uploaded = send_otlp_packed_groups(
        endpoint,
        api_key,
        resource_attrs,
        "ai-gateway-telemetry-backfill",
        per_conv,
        on_groups_completed=_mark_convs,
    )
    log(f"Antigravity 历史用量补传完成：已上传 {uploaded} 条记录（涉及 {len(per_conv)} 个会话），脚本版本 {SCRIPT_VERSION}")


def _resolve_codex_otel_creds(setup: Setup) -> tuple[str, str]:
    path = _codex_otel_home(setup) / "config.toml"
    endpoint = ""
    api_key = ""
    if path.is_file():
        config = setup.read(path)
        otel = config.get("otel") if isinstance(config.get("otel"), dict) else {}
        exporter = otel.get("exporter") if isinstance(otel.get("exporter"), dict) else {}
        otlp = exporter.get("otlp-http") if isinstance(exporter.get("otlp-http"), dict) else {}
        endpoint = str(otlp.get("endpoint") or "").strip()
        headers = otlp.get("headers") if isinstance(otlp.get("headers"), dict) else {}
        for hk, hv in headers.items():
            if hk.lower() == "authorization" and isinstance(hv, str) and hv.strip():
                api_key = re.sub(r"(?i)^bearer\s+", "", hv.strip()).strip()
                break
    if not endpoint:
        endpoint = os.environ.get("AIGW_SETUP_ENDPOINT", "").strip()
    if not api_key:
        api_key = os.environ.get("AIGW_SETUP_API_KEY", "").strip()
    if not api_key or not endpoint:
        raise SetupError(f"未检测到 Codex OTel 配置（{path} [otel]），请先执行一键开启命令")
    return _normalize_otel_logs_endpoint(endpoint), api_key


def _make_codex_otlp_record(
    *,
    event_id: str,
    session_id: str,
    model: str,
    effort: str,
    timestamp: str,
    input_tokens: int,
    output_tokens: int,
    cached_tokens: int,
    cache_write_tokens: int,
    reasoning_tokens: int,
) -> dict[str, Any]:
    attrs = [
        _otlp_kv_str("event.name", "codex.sse_event"),
        _otlp_kv_str("event.kind", "response.completed"),
        _otlp_kv_str("ai.source", "codex_byoa"),
        _otlp_kv_str("ai.event.id", event_id),
        _otlp_kv_bool("ai.backfill", True),
        _otlp_kv_str("conversation.id", session_id),
        _otlp_kv_str("model", model),
        _otlp_kv_int("input_token_count", input_tokens),
        _otlp_kv_int("output_token_count", output_tokens),
        _otlp_kv_int("cached_token_count", cached_tokens),
        _otlp_kv_int("cache_write_token_count", cache_write_tokens),
        _otlp_kv_int("reasoning_token_count", reasoning_tokens),
    ]
    if effort:
        attrs.append(_otlp_kv_str("model_reasoning_effort", effort))
    if timestamp:
        attrs.append(_otlp_kv_str("event.timestamp", timestamp))
    return {"attributes": attrs}


def _scan_codex_rollout(path: Path, prev_lines: int) -> tuple[list[dict[str, Any]], int, list[str]]:
    session_id = path.stem
    current_model = ""
    first_model = ""
    current_effort = ""
    tur_items: list[tuple[int, dict[str, Any], str]] = []
    tc_items: list[tuple[int, dict[str, Any], str]] = []
    seen_tur_ids: set[str] = set()
    prev_total_sig: tuple[int, int, int, int] | None = None
    total_lines = 0

    with path.open("r", encoding="utf-8", errors="ignore") as fh:
        for line_idx, line in enumerate(fh):
            total_lines = line_idx + 1
            if not line.strip():
                continue
            try:
                row = json.loads(line)
            except Exception:
                continue
            row_type = row.get("type")
            payload = row.get("payload") if isinstance(row.get("payload"), dict) else {}
            ts = str(row.get("timestamp") or "").strip()

            if row_type == "session_meta":
                sid = str(payload.get("id") or "").strip()
                if sid:
                    session_id = sid
            elif row_type == "turn_context":
                m = str(payload.get("model") or "").strip()
                if m:
                    current_model = m
                    if not first_model:
                        first_model = m
                eff = str(payload.get("effort") or "").strip()
                if eff:
                    current_effort = eff
            elif row_type == "token_usage_record":
                usage = payload.get("usage") if isinstance(payload.get("usage"), dict) else None
                if not usage:
                    continue
                inp = int(usage.get("input_tokens") or 0)
                out = int(usage.get("output_tokens") or 0)
                if inp <= 0 and out <= 0:
                    continue
                sid = str(payload.get("session_id") or payload.get("thread_id") or session_id).strip() or session_id
                resp_id = str(payload.get("response_id") or "").strip()
                ordinal = str(row.get("ordinal") if row.get("ordinal") is not None else line_idx)
                raw_id = f"{sid}:{resp_id}" if resp_id else f"{sid}:{ordinal}:{ts}:{inp}:{out}"
                if raw_id in seen_tur_ids:
                    continue
                seen_tur_ids.add(raw_id)
                ev_id = "ext-cdx:" + hashlib.sha256(raw_id.encode("utf-8")).hexdigest()[:24]
                rec = _make_codex_otlp_record(
                    event_id=ev_id,
                    session_id=sid,
                    model=current_model,
                    effort=current_effort,
                    timestamp=ts,
                    input_tokens=inp,
                    output_tokens=out,
                    cached_tokens=int(usage.get("cached_input_tokens") or 0),
                    cache_write_tokens=int(usage.get("cache_write_input_tokens") or 0),
                    reasoning_tokens=int(usage.get("reasoning_output_tokens") or 0),
                )
                tur_items.append((line_idx, rec, ts))
            elif row_type == "event_msg" and payload.get("type") == "token_count":
                info = payload.get("info")
                if not isinstance(info, dict):
                    continue
                last = info.get("last_token_usage")
                total = info.get("total_token_usage")
                if not isinstance(last, dict):
                    continue
                if isinstance(total, dict):
                    sig = (
                        int(total.get("input_tokens") or 0),
                        int(total.get("cached_input_tokens") or 0),
                        int(total.get("output_tokens") or 0),
                        int(total.get("total_tokens") or 0),
                    )
                    if prev_total_sig is not None and sig == prev_total_sig:
                        continue
                    prev_total_sig = sig
                else:
                    sig = (0, 0, 0, line_idx)
                inp = int(last.get("input_tokens") or 0)
                out = int(last.get("output_tokens") or 0)
                if inp <= 0 and out <= 0:
                    continue
                raw_id = f"{session_id}:{ts}:{sig[0]}:{sig[2]}:{inp}:{out}"
                ev_id = "ext-cdx:" + hashlib.sha256(raw_id.encode("utf-8")).hexdigest()[:24]
                rec = _make_codex_otlp_record(
                    event_id=ev_id,
                    session_id=session_id,
                    model=current_model,
                    effort=current_effort,
                    timestamp=ts,
                    input_tokens=inp,
                    output_tokens=out,
                    cached_tokens=int(last.get("cached_input_tokens") or 0),
                    cache_write_tokens=int(last.get("cache_write_input_tokens") or 0),
                    reasoning_tokens=int(last.get("reasoning_output_tokens") or 0),
                )
                tc_items.append((line_idx, rec, ts))

    chosen = tur_items if tur_items else tc_items
    records: list[dict[str, Any]] = []
    timestamps: list[str] = []
    for line_idx, rec, ts in chosen:
        if line_idx < prev_lines:
            continue
        if first_model:
            for attr in rec["attributes"]:
                if attr["key"] == "model" and not attr["value"].get("stringValue"):
                    attr["value"]["stringValue"] = first_model
                    break
        records.append(rec)
        if ts:
            timestamps.append(ts)
    return records, total_lines, timestamps


def codex_otel_backfill(setup: Setup, *, auto: bool = False) -> None:
    endpoint, api_key = _resolve_codex_otel_creds(setup)
    default_codex_dir = (setup.home / ".codex").resolve()
    codex_dir = _codex_otel_home(setup)
    rollouts: list[Path] = []
    for sub in ("sessions", "archived_sessions"):
        sub_dir = codex_dir / sub
        if sub_dir.is_dir():
            rollouts.extend(sorted(sub_dir.rglob("*.jsonl")))
    if not rollouts:
        log(f"未在 {codex_dir}/sessions/ 或 {codex_dir}/archived_sessions/ 发现任何历史会话日志，无需补传")
        return

    cursor_path = setup.home / ".aigw" / "codex-otel-backfill-cursor.json"
    cursor = _load_json_state(cursor_path, {"files": {}})
    file_cursors = cursor.setdefault("files", {})
    custom_prefix = (
        ""
        if codex_dir.resolve() == default_codex_dir
        else f"{hashlib.sha256(str(codex_dir.resolve()).encode('utf-8')).hexdigest()[:12]}:"
    )

    per_file: list[tuple[str, int, list[dict[str, Any]]]] = []
    all_timestamps: list[str] = []
    total_records = 0
    for fp in rollouts:
        rel_key = custom_prefix + str(fp.relative_to(codex_dir)).replace("\\", "/")
        prev_lines = int(file_cursors.get(rel_key, 0))
        recs, total_lines, ts_list = _scan_codex_rollout(fp, prev_lines)
        if recs:
            per_file.append((rel_key, total_lines, recs))
            all_timestamps.extend(ts_list)
            total_records += len(recs)

    if total_records == 0:
        log(f"所有本地 Codex 历史记录均已同步（共扫描 {len(rollouts)} 个会话文件，含已归档），无需重复补传")
        return

    time_range = f"{min(all_timestamps)} ~ {max(all_timestamps)}" if all_timestamps else "未知"
    if setup.args.dry_run:
        log(f"预演: 扫描到 {len(rollouts)} 个 Codex 会话文件（含已归档），其中 {len(per_file)} 个文件有 {total_records} 条待补传记录（时间范围: {time_range}）")
        return

    if not auto and not setup.args.yes:
        log(f"将向 {endpoint} 补传 {total_records} 条 Codex 历史用量记录（来自 {len(per_file)} 个会话文件，时间范围: {time_range}；不扣余额、自动防双算与去重）")
        if input("[aigw] 继续补传吗？[y/N] ").strip().lower() not in {"y", "yes"}:
            raise SetupError("已取消历史补传")

    resource_attrs = [
        _otlp_kv_str("service.name", "codex_cli"),
        _otlp_kv_str("ai.source", "codex_byoa"),
        _otlp_kv_bool("ai.backfill", True),
    ]
    total_batches = (total_records + BACKFILL_BATCH_SIZE - 1) // BACKFILL_BATCH_SIZE
    log(
        f"开始补传 Codex 本地历史记录：{len(per_file)} 个会话文件，"
        f"共 {total_records} 条（合批为 {total_batches} 次请求，时间范围: {time_range}）"
    )

    def _mark_files(completed: list[tuple[str, int]]) -> None:
        for rel_key, total_lines in completed:
            file_cursors[rel_key] = max(int(file_cursors.get(rel_key, 0)), total_lines)
        _save_json_state(cursor_path, cursor)

    uploaded = send_otlp_packed_groups(
        endpoint,
        api_key,
        resource_attrs,
        "codex-otel-backfill",
        per_file,
        on_groups_completed=_mark_files,
    )
    log(f"Codex 历史用量补传完成：已上传 {uploaded} 条记录（涉及 {len(per_file)} 个会话文件），脚本版本 {SCRIPT_VERSION}")


AGENT_ADAPTERS: dict[str, AgentAdapter] = {
    "codex": AgentAdapter("Unified Codex (CLI / App / IDE)", codex_config, codex_doctor),
    "claude": AgentAdapter("Claude Code", claude_config),
    "opencode": AgentAdapter("OpenCode", opencode_config),
    "antigravity-otel": AgentAdapter(
        "Antigravity Usage Telemetry (OTel only)",
        antigravity_otel_config,
        remote_verify=verify_otel_remote,
        disable=antigravity_otel_disable,
        backfill=antigravity_otel_backfill,
    ),
    "codex-otel": AgentAdapter(
        "Codex Usage Telemetry (OTel only)",
        codex_otel_config,
        remote_verify=verify_otel_remote,
        disable=codex_otel_disable,
        backfill=codex_otel_backfill,
    ),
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
                os.fchmod(handle.fileno(), 0o700 if path.suffix == ".py" else 0o600)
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
    parser.add_argument("--agent", metavar="AGENT_ID", help="override target agent ID (e.g. antigravity-otel, codex-otel)")
    action = parser.add_mutually_exclusive_group()
    action.add_argument("--disable", action="store_true", help="disable telemetry-only configuration for supported OTel adapters")
    action.add_argument("--backfill", action="store_true", help="backfill all local historical usage records for supported OTel adapters")
    parser.add_argument("--yes", action="store_true", help="skip confirmation for existing files")
    parser.add_argument("--dry-run", action="store_true", help="validate without writing")
    parser.add_argument("--models", metavar="CSV", help="OpenCode model IDs, separated by commas")
    parser.add_argument("--auth-mode", choices=("api-key", "legacy"), help="Codex authentication mode")
    parser.add_argument("--websocket", action="store_true", help=argparse.SUPPRESS)
    parser.add_argument("--skip-doctor", action="store_true", help="skip local Codex verification")
    parser.add_argument("--skip-backfill", action="store_true", help="skip automatic historical usage backfill after OTel setup")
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

        agent_id = (args.agent or os.environ.get("AIGW_SETUP_AGENT", "")).strip().lower() or "codex"
        adapter = AGENT_ADAPTERS.get(agent_id)
        if adapter is None:
            raise SetupError("不支持的客户端，请使用 --list-agents 查看可用选项")
        if args.disable:
            if adapter.disable is None:
                raise SetupError(f"{adapter.name} 不支持 --disable，请使用 --list-backups / --restore 恢复配置备份")
            adapter.disable(Setup(home, "", "", args))
            return 0
        if args.backfill:
            if adapter.backfill is None:
                raise SetupError(f"{adapter.name} 不支持 --backfill")
            adapter.backfill(Setup(home, "", "", args))
            return 0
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
        remote_ok = True
        if args.verify:
            remote_ok = adapter.remote_verify(setup)
        log(f"{adapter.name} 配置完成，脚本版本 {SCRIPT_VERSION}")
        if adapter.backfill is not None and not args.skip_backfill:
            if remote_ok:
                log(f"开始自动补传当前客户端（{adapter.name}）本地历史用量...")
                try:
                    adapter.backfill(setup, auto=True)
                except SetupError as exc:
                    log(
                        f"警告: 实时上报配置已生效，但自动历史补传未完全完成（{exc}）；已保存断点进度，可稍后单独执行 --backfill 续传",
                        error=True,
                    )
            else:
                log("提示: 因连通性自检未通过，已跳过自动历史补传；请排查网络或 API Key 后再执行 --backfill", error=True)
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
