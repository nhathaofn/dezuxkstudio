# Agent CLIs: 1:1 host integration, updates, and sign-in

DezuxkStudio connects **1:1** to each vendor's official, unmodified CLI (`agy`, `codex`, `claude`) so
subscription sign-in, sign-out, and quota work identically to the CLI on the user's computer — while
also supporting an explicit, isolated **API Key** mode via **Settings → Providers** (with zero
auto-fallback between modes).

## Where things live

| What | Where |
|---|---|
| Executable resolution order | **Custom path → Official CLI installed on this computer (PATH / KnownPaths) → Managed official copy** (`<data>/agent-cli/<provider>/`) |
| Subscription auth (Desktop) | Owned directly by the vendor CLI on this computer (Antigravity OS keyring, `~/.codex`, `~/.claude`) — DezuxkStudio never scrapes, copies, or proxies OAuth tokens. |
| API Key mode & ephemeral files | `<data>/agent-profiles/<provider>/` (isolated `CODEX_HOME`, `CLAUDE_CONFIG_DIR`, `HOME`/`--gemini-dir` when using an API key; ephemeral MCP/instruction files in subscription mode so host CLI config files are never modified). |

## Install and update

If a provider CLI is not yet installed on the computer, `internal/service/agentcli` downloads the newest
official release from the vendor's channel, verifies its checksum (SHA-256 or SHA-512), unpacks it next
to any old version, and atomically switches `current.json`. If the user already has the official CLI
installed on the machine, DezuxkStudio uses it directly instead of downloading a duplicate copy.

Config (`agent.*`): `auto_install_cli`, `auto_update_cli` (auto-update defaults on only for release builds).
`Service.ProvisionCLIs` runs once in the background at start-up; progress reaches the UI as
`ProviderInfo.Installing` / `InstallPercent`.

## Sign-in, Sign-out, and ToS Compliance

`ProviderSpec.Login` declares the official vendor sign-in command and optional fallback:

- **Google Antigravity (`agy`)** — `agy login` (browser OAuth; fallback `agy login --no-browser`), probed via `agy login --status`, runs over official `agy acp` with DezuxkStudio's HTTP MCP server passed via ACP `session/new`.
- **OpenAI Codex (`codex`)** — `codex login` (browser PKCE OAuth; fallback `codex login --device-auth`), probed via `codex login status`, runs over `codex app-server --forced-login-method chatgpt|api`.
- **Anthropic Claude (`claude`)** — `claude auth login --claudeai` (browser callback with optional paste-code fallback), probed via `claude auth status --json`, runs with strict per-turn MCP & tool isolation flags (`--restricted --tools "" --setting-sources "" --strict-mcp-config`).

Signing in or out in Subscription mode operates 1:1 on the host CLI (sign-out prompts for explicit user
confirmation before running `agy logout` / `codex logout` / `claude auth logout`).

In remote `--mode server`, consumer subscriptions are blocked (`ERR_UNAVAILABLE`); remote clients must
use an explicit **API Key** configured in **Settings → Providers**.
