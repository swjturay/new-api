# AIGW one-click setup

Version 2026.12.16.1. Use your gateway’s HTTPS URL as the endpoint. The launchers use Python 3.8 or newer and can download a checksum-verified portable interpreter if needed (trying domestic mirrors first and falling back to official upstream releases: Huawei Cloud → npmmirror → python.org on Windows; npmmirror → NJU mirror → GitHub on macOS/Linux). For Python versions without `tomllib`, they also download the checksum-pinned `tomli` wheel. No pip installation is required.

## Run setup

Both launchers accept `<endpoint> <api_key> [agent] [flags...]`. To keep the key out of the command arguments, set `AIGW_SETUP_API_KEY` in the environment first. In these examples the key is already set.

**macOS or Linux**

```sh
export AIGW_SETUP_ENDPOINT=https://gateway.example
curl -fsS https://gateway.example/scripts/aigw-setup.sh | sh -s -- codex --yes
```

**Windows PowerShell 5.1 or 7+**

```powershell
$env:AIGW_SETUP_ENDPOINT = 'https://gateway.example'
Invoke-WebRequest -UseBasicParsing "$env:AIGW_SETUP_ENDPOINT/scripts/aigw-setup.ps1" -OutFile aigw-setup.ps1
.\aigw-setup.ps1 claude --yes
```

**Run the Python helper directly**

Keep the wheel beside the helper if your Python version lacks `tomllib`. The helper accepts the gateway endpoint and key through the environment. It also supports HTTP endpoints on loopback addresses for local gateways.

```sh
AIGW_SETUP_AGENT=opencode python3 aigw-setup.py --models gpt-6.2-sol,claude-sonnet-4-6 --yes
```

| Agent | Files and behavior |
| --- | --- |
| `codex` (default) | Updates `~/.codex/config.toml` for Codex CLI, App and IDE plugins. Uses Responses over HTTP SSE and chooses a model from the gateway’s list. `--auth-mode legacy` also updates `~/.codex/auth.json` and selects file-based credential storage. |
| `claude` | Updates the gateway environment settings in `~/.claude/settings.json` and preserves other settings. |
| `opencode` | Updates `~/.config/opencode/opencode.json` with gateway providers grouped by model family. Use `--models CSV` when the gateway model list is unavailable. |
| `antigravity-otel` | Telemetry-only (does not alter Antigravity model routing). Installs the local Stop-hook plugin under `~/.gemini/config/plugins/ai-gateway-telemetry/` (and syncs `plugin.json`/`hooks.json` into any discovered T3 Code Antigravity ACP provider profiles under `~/.t3/userdata/providers/antigravity/*/config/plugins/`), writes `~/.aigw/telemetry.json`, verifies connectivity, and automatically backfills local Antigravity historical usage (unless `--skip-backfill` is passed). Supports `--disable`. |
| `codex-otel` | Telemetry-only (preserves existing `model_provider`, `model`, and `auth.json`). Merges only `[otel]` and `[otel.exporter.otlp-http]` into `~/.codex/config.toml` (or `$CODEX_HOME/config.toml` when `CODEX_HOME` is set) with `log_user_prompt = false`, verifies connectivity, and automatically backfills local Codex historical usage (unless `--skip-backfill` is passed). Supports `--disable`. |

## Preview, verify, disable and restore

- `--list-agents` prints supported agent IDs.
- `--agent AGENT_ID` overrides `AIGW_SETUP_AGENT` (useful with `--disable`, where no API key is required).
- `--disable` disables telemetry-only configuration for `antigravity-otel` (removes plugin & `~/.aigw/telemetry.json`) or `codex-otel` (backs up `~/.codex/config.toml` and removes only `[otel]`). Supports `--dry-run` and `--yes`.
- `--backfill` scans and uploads all local historical usage records (including archived conversations) for the selected adapter (`antigravity-otel` or `codex-otel`). Packs records across conversations/files into 100-item batches with WAF-safe pacing and automatic `429`/`418` backoff retries, reuses locally configured credentials without requiring an API key on the command line, updates local cursors per completed conversation/file, and supports `--dry-run` and `--yes`.
- `--skip-backfill` skips the automatic historical usage backfill that normally runs right after `antigravity-otel` or `codex-otel` setup succeeds.
- `--dry-run` validates the candidate and lists affected files. It skips writes and post-write checks. Model discovery can still run for Codex and OpenCode.
- `--yes` skips confirmation before updating existing files.
- `--list-backups` lists backups under the config root. `--restore BACKUP_FILE` validates and restores a backup, saving a separate backup of the current file first.
- `--skip-doctor` skips local Codex diagnostics. A failed configuration or credentials check rolls back the write.
- `--verify` is enabled by default. It checks `GET /v1/models` with an 8-second timeout after setup. A remote authorization or network failure produces a warning and keeps the local configuration. Use `--skip-verify` to skip this check.

Existing files are backed up as `<file>.aigw-backup-YYYYMMDD-HHMMSS`. The helper writes UTF-8 without a BOM and uses mode `0600` for configuration files and backups on Unix. Codex TOML formatting and comments can change during setup. The backup preserves the original bytes.

## Environment variables

| Variable | Purpose |
| --- | --- |
| `AIGW_SETUP_ENDPOINT` | Gateway URL. A trailing `/v1` or `/v1beta` is normalized. |
| `AIGW_SETUP_API_KEY` | Gateway API key. |
| `AIGW_SETUP_AGENT` | Agent ID. Defaults to `codex`. |
| `AIGW_SETUP_CONFIG_DIR` | Override the home directory used for configuration paths. |
| `AIGW_SETUP_OPENCODE_MODELS` | Comma-separated OpenCode model IDs. `--models` takes precedence. |
| `AIGW_SETUP_CODEX_AUTH_MODE` | `api-key` (default) or `legacy`. `--auth-mode` takes precedence. |
| `AIGW_SETUP_CODEX_WEBSOCKET` | Set to `true` to use the Codex WebSocket transport. |
| `AIGW_SETUP_PY_URL` | Override the URL used by the launchers to download `aigw-setup.py`. The wheel must be available beside it. |

To add an agent, register its ID and an `AgentAdapter` in `aigw-setup.py`. The adapter prepares files through `Setup.read` and can supply a local verification callback. The launchers forward the agent ID and options to the helper.
