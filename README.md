# HostMCP

[日本語版はこちら](README.ja.md)

**Controlled Host OS Access for AI Agents via MCP**

HostMCP is an MCP server that runs on the host OS, giving AI assistants (such as Claude Code) inside an AI Sandbox controlled access to the host environment — Docker containers, host tools, and host OS commands — through configurable security policies.

For the AI Sandbox template that uses HostMCP, see [ai-sandbox](https://github.com/YujiSuzuki/ai-sandbox).

---

## Table of Contents

- [Features](#features)
- [Installation](#installation)
- [Server Startup](#server-startup)
- [Connecting AI Assistants](#connecting-ai-assistants)
  - [Pattern A: With ai-sandbox template](#pattern-a-with-ai-sandbox-template)
  - [Pattern B: Any DevContainer](#pattern-b-any-devcontainer-without-ai-sandbox)
  - [Pattern C: Claude Desktop](#pattern-c-claude-desktop-and-other-desktop-ai-apps)
- [CLI Commands](#cli-commands)
  - [Setup Commands](#setup-commands)
  - [Current Container Commands](#current-container-commands)
  - [Host Tools Management Commands](#host-tools-management-commands)
  - [Host OS Commands (Direct Docker Access)](#host-os-commands-direct-docker-access)
  - [Client Commands (Via HTTP API)](#client-commands-via-http-api)
- [Security Modes](#security-modes)
- [Authentication](#authentication)
- [Configuration Reference](#configuration-reference)
  - [File Access Blocking (blocked_paths)](#file-access-blocking-blocked_paths)
  - [Output Masking](#output-masking)
  - [Host Path Masking](#host-path-masking)
  - [Permissions](#permissions)
  - [Default Commands (exec_whitelist)](#default-commands-exec_whitelist-)
  - [Dangerous Mode (exec_dangerously)](#dangerous-mode-exec_dangerously)
  - [Host Tools (host_access.host_tools)](#host-tools-host_accesshost_tools)
  - [Host Commands (host_access.host_commands)](#host-commands-host_accesshost_commands)
  - [Logging](#logging)
  - [Audit Logging (audit)](#audit-logging-audit)
- [Architecture](#architecture)
- [Design Philosophy](#design-philosophy)
- [Provided MCP Tools](#provided-mcp-tools)
- [Troubleshooting](#troubleshooting)
- [License](#license)
- [Acknowledgments](#acknowledgments)

---

## Features

- 🐳 **Docker container access** — Logs, exec, inspect, stats, lifecycle (start/stop/restart)
- 🔧 **Host tool execution** — Run approved scripts in `.sandbox/host-tools/` with a human approval workflow
- 💻 **Host OS commands** — Execute whitelisted CLI commands on the host OS
- 🔒 **Security-first design** — Whitelist-based access control, output masking, blocked paths
- 🤖 **MCP client support** — Connect from MCP clients that support the HTTP+SSE transport, such as Claude Code
- 🚀 **Zero dependencies** — Single binary, no runtime requirements
- 🌐 **Cross-platform** — Windows, macOS (Intel & Apple Silicon), Linux
- 📝 **Audit logging** — All operations can be logged for compliance

## Installation

Run on the host OS.

**Prerequisites:** Go 1.25 or later (only needed for `go install` / building from source), and Docker Engine (Docker Desktop or OrbStack) running on the host.

**Go Install (Recommended)**
```bash
go install github.com/YujiSuzuki/hostmcp@latest
```

**Prebuilt Binary (no Go required)**

**macOS (Apple Silicon)**
```bash
curl -L https://github.com/YujiSuzuki/hostmcp/releases/latest/download/hostmcp_darwin_arm64 -o hostmcp
chmod +x hostmcp
sudo mv hostmcp /usr/local/bin/
```

**macOS (Intel)**
```bash
curl -L https://github.com/YujiSuzuki/hostmcp/releases/latest/download/hostmcp_darwin_amd64 -o hostmcp
chmod +x hostmcp
sudo mv hostmcp /usr/local/bin/
```

**Windows**
1. Download `hostmcp_windows_amd64.exe` from [Releases](https://github.com/YujiSuzuki/hostmcp/releases)
2. Place in a folder (e.g., `C:\tools\`)
3. Add to PATH or use the full path

**Linux**
```bash
curl -L https://github.com/YujiSuzuki/hostmcp/releases/latest/download/hostmcp_linux_amd64 -o hostmcp
chmod +x hostmcp
sudo mv hostmcp /usr/local/bin/
```

**Build from Source**
```bash
git clone https://github.com/YujiSuzuki/hostmcp.git
cd hostmcp
make install  # Installs to ~/go/bin/
```

## Server Startup

### Preparing the Configuration File

Use `hostmcp init` to generate a config file inside your workspace:

```bash
hostmcp init --workspace /path/to/workspace
```

This creates `.sandbox/config/hostmcp.yaml` in the workspace directory. To set a custom port at the same time:

```bash
hostmcp init --workspace /path/to/workspace --port 18080
```

| Flag | Description |
|------|-------------|
| `--workspace` | Target workspace directory (required) |
| `--port` | Port number to set in the generated config (default: 18080) |
| `--force` | Overwrite an existing config file |

Alternatively, copy the example config manually:

```bash
cp configs/hostmcp.example.yaml hostmcp.yaml
nano hostmcp.yaml
```

Example configuration:
```yaml
server:
  port: 18080
  host: "127.0.0.1"

security:
  mode: "moderate"  # strict, moderate, or permissive

  allowed_containers:
    - "myapp-*"
    - "mydb-*"

  exec_whitelist:
    "myapp-api":
      - "npm test"
      - "pytest /app/tests"
    "*":
      - "pwd"
```

### Starting the Server

```bash
# Run on host OS
hostmcp serve --config .sandbox/config/hostmcp.yaml
```

> **Alternative:** If you copied the example config manually instead of using `hostmcp init`, point `--config` at that file instead, e.g. `hostmcp serve --config hostmcp.yaml`.

> **Sponsor message:** `hostmcp serve` prints a short sponsor message at startup. Pass `--no-thanks` to suppress it.

Output looks like:
```
2026-01-22 12:55:17 INFO  Starting HostMCP server version=dev security_mode=moderate port=18080 log_level=info
2026-01-22 12:55:17 INFO  Found accessible containers count=3
2026-01-22 12:55:17 INFO  MCP server listening url=http://127.0.0.1:18080 health_check=http://127.0.0.1:18080/health sse_endpoint=http://127.0.0.1:18080/sse
2026-01-22 12:55:17 INFO  Press Ctrl+C to stop
```

### Verbosity Levels

Use the `-v` flag to increase log verbosity for debugging:

```bash
hostmcp serve --config hostmcp.yaml -v      # Level 1: JSON request/response output
hostmcp serve --config hostmcp.yaml -vv     # Level 2: DEBUG level + JSON output
hostmcp serve --config hostmcp.yaml -vvv    # Level 3: Full debug (all noise shown)
hostmcp serve --config hostmcp.yaml -vvvv   # Level 4: Full debug + HTTP headers
```

| Level | Flag | Description |
|-------|------|-------------|
| 0 | (none) | Normal INFO level, minimal output |
| 1 | `-v` | JSON request/response display, uninitialized connections filtered |
| 2 | `-vv` | DEBUG level + JSON output, uninitialized connections filtered |
| 3 | `-vvv` | Full debug, all connections shown including noise |
| 4 | `-vvvv` | Full debug plus raw HTTP headers |

**Note:** "Noise" refers to uninitialized SSE connections (e.g., VS Code extension probes). Levels 0-2 filter these to keep logs clean.

### Logging Features

**Request numbers:** Each request is assigned a unique number `[#N]` for tracking when multiple requests are processed concurrently:

```
═══ [#1] ═══════════════════════════════════════════════════════════
▼ REQUEST client=claude-code method=tools/call tool=list_containers id=2
...
═══ [#1] ═══════════════════════════════════════════════════════════
```

**Client identification:** The server displays client names (from MCP `clientInfo`) in logs:
- `claude-code` — Claude Code extension
- `hostmcp-go-client` — HostMCP CLI client (with `--client-suffix` for custom suffixes)

**Graceful shutdown:** When the server stops (Ctrl+C):
- Waits up to 2 seconds for active connections to close
- Force-closes remaining connections after timeout
- Displays a summary of uninitialized connection User-Agents:
  ```
  Uninitialized connection summary: claude-code/2.1.7: 81, node: 1
  ```

### Running Multiple Instances

Run multiple HostMCP servers simultaneously by using different ports and config files:

```bash
# Development instance (permissive)
hostmcp serve --port 18080 --config dev.yaml

# Another project (strict)
hostmcp serve --port 8081 --config strict.yaml
```

## Connecting AI Assistants

HostMCP works with MCP clients that support the HTTP+SSE transport. Choose the pattern that fits your setup.

### Pattern A: With ai-sandbox template

The [ai-sandbox](https://github.com/YujiSuzuki/ai-sandbox) template handles MCP registration automatically via `setup-hostmcp.sh`. See the ai-sandbox README for details.

### Pattern B: Any DevContainer (without ai-sandbox)

HostMCP works with any existing DevContainer — no special template required.

**1. Start HostMCP on the host OS**
```bash
hostmcp init --workspace /path/to/your-project
hostmcp serve --config /path/to/your-project/.sandbox/config/hostmcp.yaml
```

**2. Register inside the DevContainer**
```bash
# Claude Code
claude mcp add --transport sse --scope user hostmcp \
  http://host.docker.internal:18080/sse

# Gemini CLI
gemini mcp add --transport sse hostmcp \
  http://host.docker.internal:18080/sse
```

**3. Reconnect**

In Claude Code: `/mcp` → "Reconnect"

> `host.docker.internal` resolves to the host OS from inside any Docker container (Docker Desktop / OrbStack). No extra configuration needed.

### Pattern C: Claude Desktop (and other desktop AI apps)

Claude Desktop can only reach external tools via MCP — it cannot run `docker` commands directly. HostMCP fills that gap.

**1. Start HostMCP on the host OS** (same as above)

**2. Add to Claude Desktop**

Open Claude Desktop settings → MCP Servers → Add server:

```json
{
  "mcpServers": {
    "hostmcp": {
      "url": "http://localhost:18080/sse"
    }
  }
}
```

Or via CLI:
```bash
claude mcp add --transport sse hostmcp http://localhost:18080/sse
```

> Use `localhost` (not `host.docker.internal`) since Claude Desktop runs on the host OS directly.

---

Once connected, AI assistants can access your containers:

```
User: "Check the myapp-api container logs"
Claude: [Uses HostMCP] "I can see 500 errors in the logs..."

User: "Run tests in the API container"
Claude: [Uses HostMCP] "Running npm test... 3 tests passed"
```

## CLI Commands

HostMCP provides two types of CLI commands:

### Setup Commands

```bash
# Generate a config file for a workspace
hostmcp init --workspace /path/to/workspace

# With a custom port
hostmcp init --workspace /path/to/workspace --port 18080

# Overwrite an existing config
hostmcp init --workspace /path/to/workspace --force
```

> **`--config` vs `--workspace`:** `hostmcp serve`, `hostmcp tools sync`, and `hostmcp tools list` all require either `--config <path>` or `--workspace <path>` (mutually exclusive). If `--workspace` is given, the config file is derived as `{workspace}/.sandbox/config/hostmcp.yaml`. `workspace_root` (see [Host Tools](#host-tools-host_accesshost_tools)) is the directory HostMCP treats as the project root for staging/approving host tools and resolving relative paths — normally it comes from `--workspace`, or from the config file's own `host_access.workspace_root` when `--config` is used directly. To reuse the same `hostmcp.yaml` (via `--config`) while pointing at a different workspace directory, use `--workspace-root` instead — it only overrides `workspace_root` and does not affect config resolution.

### Current Container Commands

The "current container" feature (`cli.current_container` in config, enabled by default) lets you set a default container so you don't need `-c`/`--container` on every command:

```bash
# Set the current container
hostmcp use myapp-api

# logs/stats/exec now default to the current container
hostmcp logs
hostmcp stats
hostmcp exec "npm test"

# Clear the current container
hostmcp use --clear
```

> **Security note:** In non-sandboxed environments where an AI assistant could run CLI commands directly on the host OS (not through MCP), the current-container feature could lead to unintended behavior. Set `cli.current_container.enabled: false` in that case.

### Host Tools Management Commands

Host tools placed in staging directories (e.g. `.sandbox/host-tools/`) must be approved before HostMCP will run them:

```bash
# Interactively review and approve staged host tools
hostmcp tools sync

# Same, but starting the server immediately after sync
hostmcp serve --sync

# List currently approved and pending host tools
hostmcp tools list
```

> **Note:** If `workspace_root` was not given explicitly via `--workspace`/`--workspace-root` (i.e. it came from the `--config` file as-is), `hostmcp tools sync` first asks you to confirm the resolved workspace (`Continue with this workspace? [y/N]`) before approving anything. It defaults to **no** on empty input or EOF, so running it non-interactively (e.g. in CI) without `--workspace`/`--workspace-root` will abort rather than sync.

> **Development mode:** `hostmcp serve --dev` also loads tools straight from `staging_dirs`, bypassing the `hostmcp tools sync` approval step (precedence: staging > approved > common). Convenient while iterating on a host tool locally; avoid in shared or production-like environments since it skips human review. Tools loaded from staging get no values from the host tool env files (see [Environment Variables for Host Tools](#environment-variables-for-host-tools)).

### Host OS Commands (Direct Docker Access)

These access the Docker socket directly and must be run **on the host OS**:

```bash
# List accessible containers
hostmcp list

# Get container logs
hostmcp logs myapp-api --tail 100

# Execute a whitelisted command
hostmcp exec -c myapp-api "npm test"

# Show container details with summary (default)
hostmcp inspect myapp-api

# Show container details as full JSON
hostmcp inspect myapp-api --json

# Get container stats
hostmcp stats myapp-api
```

> **Note:** Unlike `logs`/`inspect`/`stats`, `exec` takes the command to run as its positional argument, so the container must be given via `-c`/`--container` (or omitted if a [current container](#current-container-commands) is set).

**`list` output example:**
```
NAME              ID            IMAGE           STATE    STATUS          PORTS
myapp-api         4a2e541171d9  node:18-alpine  running  Up 5 minutes    0.0.0.0:3000->3000/tcp
myapp-proxy       8b3f621283e1  nginx:alpine    running  Up 5 minutes    0.0.0.0:80->80/tcp
```

**`inspect` summary output example:**
```
=== Container Summary: myapp-api ===

State:    running
Started:  2024-01-15T10:30:00Z
Image:    node:18-alpine

--- Network ---
  bridge:
    IP:      172.17.0.2
    Gateway: 172.17.0.1

--- Ports ---
  0.0.0.0:3000 -> 3000/tcp

--- Mounts ---
  /path/to/workspace -> /app (rw)

--- Full Details (JSON) ---
{ ... }
```

### Client Commands (Via HTTP API)

These connect to the HostMCP server via HTTP and can be used **inside an AI Sandbox**:

```bash
# List containers via HostMCP server
hostmcp client list

# Get container logs via server
hostmcp client logs securenote-api --tail 100

# Show container details via server (default: summary)
hostmcp client inspect securenote-api

# Show container details via server (full JSON)
hostmcp client inspect securenote-api --json

# Get container stats via server
hostmcp client stats securenote-api

# Execute a command via server
hostmcp client exec securenote-api "npm test"

# Custom server URL
hostmcp client list --url http://localhost:18080

# Or use an environment variable
export HOSTMCP_SERVER_URL=http://host.docker.internal:18080
hostmcp client list

# Set a custom timeout (seconds)
hostmcp client --timeout 120 exec securenote-api "npm run build"

# Or use an environment variable
export HOSTMCP_TIMEOUT=120
hostmcp client exec securenote-api "npm run build"
```

**Client command flags:**

| Flag | Env var | Default | Description |
|------|---------|---------|-------------|
| `--url` | `HOSTMCP_SERVER_URL` | `server.port` from the resolved workspace's `hostmcp.yaml`, else `http://host.docker.internal:18080` | HostMCP server URL |
| `--client-suffix` / `-s` | `HOSTMCP_CLIENT_SUFFIX` | (none) | Suffix appended to client name |
| `--timeout` | `HOSTMCP_TIMEOUT` | `30` | Timeout in seconds for HTTP requests and tool call responses |

> **About timeout:** `--timeout` applies to both sending HTTP requests and waiting for responses via SSE. Increase it for long-running commands like `npm run build`. The SSE connection itself (session keep-alive) is not affected by this timeout.

**Which to use:**
- **Host OS commands**: When you have direct Docker socket access
- **Client commands**: Inside AI Sandbox, or environments without Docker socket access

## Security Modes

### Strict Mode
- Read-only operations (logs, inspect, stats)
- No command execution
- Most restrictive and safest

### Moderate Mode (Recommended)
- Read operations allowed
- Command execution limited to whitelisted commands
- Good balance of safety and functionality

### Permissive Mode
- All operations allowed
- Use only in trusted development environments

## Authentication

The current version **does not implement** authentication.

HostMCP is designed for local development environments and binds to localhost by default.

**Future plans:**
- Optional authentication via configuration file
- Token-based authentication for remote access
- Implementation based on user demand

If you need authentication, please start a [Discussion](https://github.com/YujiSuzuki/hostmcp/discussions).

## Configuration Reference

For complete configuration options, see [configs/hostmcp.example.yaml](configs/hostmcp.example.yaml):
- Container whitelist patterns
- Per-container command whitelists
- Audit logging
- Port and host settings

### File Access Blocking (blocked_paths)


#### Configuration Example

```yaml
security:
  blocked_paths:
    # Manually blocked paths
    manual:
      "securenote-api":
        - "/.env"
        - "/secrets/*"
      "*":  # Applies to all containers
        - "*.key"
        - "*.pem"

    # Auto-import from DevContainer settings
    auto_import:
      enabled: true
      workspace_root: "."

      # Files to scan
      scan_files:
        - ".devcontainer/docker-compose.yml"
        - ".devcontainer/devcontainer.json"

      # Global patterns (applied to all containers)
      global_patterns:
        - ".env"
        - "*.key"
        - "secrets/*"

      # Import from Claude Code settings
      claude_code_settings:
        enabled: true
        max_depth: 1  # Depth for scanning subdirectories
        settings_files:
          - ".claude/settings.json"
          - ".claude/settings.local.json"

      # Import from Gemini Code Assist exclusion files (.aiexclude, .geminiignore)
      # Same shape as claude_code_settings above; enabled by default.
      gemini_settings:
        enabled: true
        max_depth: 1
        settings_files:
          - ".aiexclude"
          - ".geminiignore"
```

#### max_depth Behavior

`max_depth` controls the depth for scanning Claude Code settings files:

```
/workspace/                          ← where hostmcp serve is launched
├── .claude/settings.json            ← ✅ scanned (depth 0)
├── demo-apps/
│   └── .claude/settings.json        ← ✅ scanned (depth 1)
├── demo-apps-ios/
│   └── .claude/settings.json        ← ✅ scanned (depth 1)
└── demo-apps/subproject/
    └── .claude/settings.json        ← ❌ not scanned (depth 2)
```

| max_depth | Behavior |
|-----------|----------|
| 0 | workspace_root only |
| 1 | Up to 1 level deep |
| 2 | Up to 2 levels deep |

#### Integration with Claude Code Settings

Patterns from `permissions.deny` in Claude Code's `.claude/settings.json` can be automatically imported:

```json
{
  "permissions": {
    "deny": [
      "Read(securenote-api/.env)",
      "Read(**/*.key)",
      "Read(**/secrets/**)"
    ]
  }
}
```

This unifies Claude Code's DevContainer settings with HostMCP's blocking policy.

#### Blocked Access Response

When access is blocked, a detailed reason is returned:

```json
{
  "blocked": true,
  "reason": "claude_code_settings_deny",
  "pattern": "**/*.key",
  "source": "demo-apps/.claude/settings.json",
  "hint": "This path is blocked by Claude Code settings (permissions.deny)..."
}
```

### Output Masking

HostMCP automatically masks sensitive data (passwords, API keys, tokens) in tool output before returning it to AI assistants.

```yaml
security:
  output_masking:
    enabled: true
    replacement: "[MASKED]"

    # Regex patterns to detect sensitive data
    patterns:
      - '(?i)(password|passwd|pwd)\s*[=:]\s*["'']?[^\s"''\n]+["'']?'
      - '(?i)(api[_-]?key|secret[_-]?key)\s*[=:]\s*["'']?[^\s"''\n]+["'']?'
      - '(?i)bearer\s+[a-zA-Z0-9._-]+'
      - 'sk-[a-zA-Z0-9]{20,}'
      - '(?i)(postgres|mysql|mongodb|redis)://[^:]+:[^@]+@'

    # Which outputs to mask
    apply_to:
      logs: true      # get_logs, search_logs
      exec: true      # exec_command
      inspect: true   # inspect_container (environment variables)
```

**Example:**
```
# Raw output
DATABASE_URL=postgres://admin:secret123@db:5432/app

# After masking
DATABASE_URL=[MASKED]db:5432/app
```

### Host Path Masking

When host OS paths contain the user's home directory, the home directory portion is masked to hide it from AI.

```yaml
security:
  host_path_masking:
    enabled: true           # Enable path masking (default: true)
    replacement: "[HOST_PATH]"
```

**Supported paths:**
- macOS: `/Users/username/...` → `[HOST_PATH]/...`
- Linux: `/home/username/...` → `[HOST_PATH]/...`
- Windows: `C:\Users\username\...` → `[HOST_PATH]\...`

**Example (inspect_container output):**
```json
// Raw output
{"Source": "/Users/john/workspace/myapp/.env"}

// After masking
{"Source": "[HOST_PATH]/workspace/myapp/.env"}
```

> **Note:** This masking applies only to MCP tool output. CLI commands (`hostmcp inspect`) show full paths since they are user-facing.

### Permissions

Control globally allowed operations:

```yaml
security:
  permissions:
    logs: true       # Allow log retrieval (get_logs, search_logs)
    inspect: true    # Allow container inspection
    stats: true      # Allow resource statistics
    exec: true       # Allow exec execution (subject to exec_whitelist)
    lifecycle: false # Allow start/stop/restart_container (disabled by default)
```

### Default Commands (exec_whitelist `"*"`)

Using `"*"` as the container name defines commands available to all containers:

```yaml
security:
  exec_whitelist:
    # Container-specific commands
    "myapp-api":
      - "npm test"
      - "npm run lint"

    # Default commands for all containers
    "*":
      - "pwd"
      - "whoami"
      - "date"
```

> **Security warning:** Do not add `env`, `printenv`, or `echo *` to the default whitelist. These can expose all environment variables, including secrets.

> **Temporary commands:** `hostmcp serve --allow-exec <container:command>` adds a command to `exec_whitelist` for the running server only, without editing the config file. Useful for a one-off debugging session. Repeat the flag for multiple entries.

### Dangerous Mode (exec_dangerously)

When commands like `tail`, `grep`, or `cat` that are not whitelisted are needed for debugging, HostMCP provides a "dangerous mode" that allows these commands while maintaining `blocked_paths` restrictions.

#### Why Is Dangerous Mode Needed?

Docker's `get_logs` only shows stdout/stderr. To view log files like `/var/log/app.log`, you need `tail` or `cat`. However, adding these to `exec_whitelist` would allow reading arbitrary files, including those containing secrets.

Dangerous mode solves this:
1. Allows specific commands (e.g., `tail`, `cat`, `grep`)
2. File paths are still checked against `blocked_paths`
3. Pipes (`|`), redirects (`>`), and path traversal (`..`) are blocked

#### Configuration

```yaml
security:
  exec_dangerously:
    enabled: false  # Global enable/disable
    commands:
      # Container-specific commands
      "securenote-api":
        - "tail"
        - "head"
        - "cat"
        - "grep"
      # Global commands (all containers)
      "*":
        - "tail"
        - "ls"
```

#### Server Startup Flags

Enable dangerous mode at startup without modifying the configuration file:

```bash
# Enable for specific containers
hostmcp serve --dangerously=securenote-api,demo-app

# Enable for all containers
hostmcp serve --dangerously-all
```

These flags:
- Set `exec_dangerously.enabled = true`
- Add default commands: `tail`, `head`, `cat`, `grep`, `less`, `wc`, `ls`, `find`

| Flag | Behavior |
|------|----------|
| `--dangerously=container1,container2` | **Clears** existing `exec_dangerously.commands` and enables only for specified containers |
| `--dangerously-all` | **Merges** with existing settings and adds commands to `"*"` (all containers) |

> To strictly limit dangerous mode to specific containers, use `--dangerously=container`. To broadly enable it while preserving container-specific settings, use `--dangerously-all`.

#### Usage

**MCP tools (Claude Code):**
```json
{
  "tool": "exec_command",
  "arguments": {
    "container": "securenote-api",
    "command": "tail -100 /var/log/app.log",
    "dangerously": true
  }
}
```

**CLI:**
```bash
# Direct (host OS)
hostmcp exec --dangerously -c securenote-api "tail -100 /var/log/app.log"

# Client (AI Sandbox)
hostmcp client exec --dangerously --url http://host.docker.internal:18080 securenote-api "tail -100 /var/log/app.log"
```

#### Security Model

```
Request with dangerously=true
    ↓
1. Is exec_dangerously.enabled = true? (server config)
    ↓
2. Is the base command in exec_dangerously.commands?
    ↓
3. Check for pipes (|), redirects (>), path traversal (..)
    ↓
4. Extract file paths from command
    ↓
5. Check each path against blocked_paths
    ↓
Execute if all checks pass
```

**Examples blocked by design:**
- `cat /secrets/key.pem` → blocked by `blocked_paths`
- `cat /etc/passwd | grep root` → pipes not allowed
- `cat ../secrets/key` → path traversal not allowed
- `rm /var/log/app.log` → `rm` is not in `exec_dangerously.commands`

> **Security note:** Clients must explicitly set `dangerously=true`. This "opt-in" design ensures conscious acknowledgment when using dangerous mode.

#### Hint Messages on Errors

When trying to execute a command that isn't whitelisted but is available in dangerous mode, a hint is shown:

```
command not whitelisted: tail (hint: this command is available with dangerously=true)
```

#### Checking Available Commands

Use `hostmcp client commands` to see both whitelisted and dangerous commands:

```bash
$ hostmcp client commands
CONTAINER           ALLOWED COMMANDS
---------           ----------------
* (all containers)  pwd
                    whoami
securenote-api      npm test
                    npm run lint

CONTAINER           DANGEROUS COMMANDS (requires dangerously=true)
---------           ----------------------------------------------
* (all containers)  tail
                    ls
securenote-api      tail
                    cat
                    grep

Note: Commands with '*' wildcard match any suffix. Dangerous commands require dangerously=true parameter.
```

### Host Tools (host_access.host_tools)

Host tools are approved scripts that AI assistants can run on the host OS via `run_host_tool`. Tools staged in a workspace directory must be approved with `hostmcp tools sync` before they can run (see [Host Tools Management Commands](#host-tools-management-commands)).

```yaml
host_access:
  workspace_root: "."

  host_tools:
    enabled: true

    # Approved tools directory (outside workspace, not writable by AI)
    # Tools are organized per-project: <approved_dir>/<project-id>/
    # <project-id> is derived automatically from the workspace path
    # (format: <dir-name>-<short-hash>, e.g. "my-project-a1b2c3d4") — run
    # `hostmcp tools list` to see the resolved value for your workspace.
    approved_dir: "~/.hostmcp/host-tools"

    # Staging directories where new tools are proposed (inside workspace)
    staging_dirs:
      - ".sandbox/host-tools"

    # Load tools from _common/ subdirectory of approved_dir (shared across projects)
    common: true

    allowed_extensions:
      - ".sh"
      - ".go"
      - ".py"
    timeout: 60  # seconds; used for any tool that doesn't declare its own @timeout
    max_tool_timeout: 1800  # seconds; ceiling that a tool's own @timeout is clamped to (0 = no ceiling)

    max_output_bytes: 102400  # 100 KB; set to 0 to disable
    large_output_dir: ".sandbox/tmp"  # relative to workspace root
```

#### Per-Tool Timeout Declaration

A tool that regularly needs more time than the global `timeout` (a slow build or test suite, for example) can declare its own timeout directly in its header comment, instead of raising the global default for every tool:

```bash
#!/bin/bash
# my-slow-build.sh
# @timeout: 600
# Runs the full build, which can take several minutes.
```

```go
// @timeout: 600
// Runs the full build, which can take several minutes.
package main
```

The declared value only takes effect once the script is approved via `hostmcp tools sync` — approval is what lets a human reviewer actually see the `@timeout:` line before granting it. To make sure that review isn't skippable, `hostmcp tools sync` prints any `@timeout:` declaration directly in the approval prompt (for both new and updated tools), before asking `[y/N]`, rather than requiring the reviewer to opt into `d(iff)` to notice it:

```
  New tool found:
    my-slow-build.sh - "Runs the full build, which can take several minutes."
    Source: /workspace/.sandbox/host-tools/my-slow-build.sh
    ⚠️  Declares custom timeout: @timeout: 600s (global default is 60s)
    → Copy to ~/.hostmcp/host-tools/my-project-a1b2c3d4/my-slow-build.sh? [y/N]
```

A declared value above `max_tool_timeout` is clamped, not honored as-is — this ceiling can only be raised by a human editing `hostmcp.yaml`, never by an AI or by a script declaring a larger value. If a run is cut short this way, the timeout error explains that the ceiling (not the declaration) is the binding constraint, since re-declaring a larger `@timeout:` would have no effect.

#### `client_timeout_seconds`: Avoiding a Client/Server Timeout Mismatch

HostMCP's own execution timeout (above) is independent from how long the *calling MCP client* is willing to wait for a `run_host_tool` response — the server has no way to know that on its own. If a tool's execution timeout exceeds HostMCP's global default (`host_access.host_tools.timeout`) and the client gives up waiting before the tool finishes, the tool still runs to completion on the host, but the result is never delivered — wasting the run for nothing.

To avoid this, `run_host_tool` accepts an optional `client_timeout_seconds` argument: the number of seconds the calling MCP client will actually wait for this call's response (see [Which Value to Pass](#which-value-to-pass) below). This is **only required when the tool's own effective timeout exceeds the global default** — ordinary, fast tools are unaffected and never need to declare it.

When required and missing, or declared too low, HostMCP refuses to run the tool at all rather than executing it on the host only for the client to give up before the result arrives:

```
this tool's execution timeout (600s) exceeds the server default (60s); pass
client_timeout_seconds (>= 600s) so the server can confirm your MCP client
will wait long enough — otherwise the tool would run on the host only for your
client to give up before the result arrives. Note: client_timeout_seconds is a
self-reported value only, it does not itself make your client wait longer.
HostMCP sends progress notifications while the tool runs, so a client that
restarts its timeout on them (e.g. Claude Code with neither MCP_TOOL_TIMEOUT
nor a per-server timeout configured) can call run_host_tool directly with
client_timeout_seconds=600. If your client won't actually wait 600 seconds,
call the tool via `hostmcp client --timeout 600` instead (e.g. in a
backgrounded shell call)
```

```
declared client_timeout_seconds (120s) is shorter than this tool's actual
execution timeout (600s); refusing to run it on the host to avoid wasting the
run. Note: client_timeout_seconds is a self-reported value only, it does not
itself make your client wait longer. HostMCP sends progress notifications
while the tool runs, so a client that restarts its timeout on them (e.g.
Claude Code with neither MCP_TOOL_TIMEOUT nor a per-server timeout configured)
can call run_host_tool directly with client_timeout_seconds=600. If your
client won't actually wait 600 seconds, call the tool via `hostmcp client
--timeout 600` instead (e.g. in a backgrounded shell call)
```

This check is a pre-flight guard only — it does not itself change how long the tool actually runs (that's still controlled by `@timeout` and `max_tool_timeout` above), and it does not detect an already-mismatched client after the fact; it simply refuses to start a run that looks likely to be abandoned. Critically, declaring `client_timeout_seconds` is a self-report, not a directive — it does not itself extend how long the calling client actually waits. A caller that declares a larger value than it can actually wait will pass this check and still lose the result to its own real timeout.

##### Which Value to Pass

While a tool is running, HostMCP sends an MCP progress notification every 15 seconds to clients that request them (by including a `progressToken` in the call). Clients that restart their timeout on these notifications can wait for tools that run longer than that timeout.

| Caller | Value to pass |
|--------|---------------|
| Claude Code, neither `MCP_TOOL_TIMEOUT` nor a per-server `timeout` configured | The tool's own execution timeout (`@timeout`). Without progress notifications, Claude Code aborts a call after 300 seconds |
| Claude Code, either of them configured | The configured value in milliseconds divided by 1000. If both are configured, the per-server `timeout` (in the server's MCP settings, e.g. `.mcp.json`) takes precedence. This limit applies to the whole call, and progress notifications do not extend it |
| `hostmcp client` | Nothing: the `--timeout` value is passed automatically |
| Other MCP clients | The client's own limit. Whether progress notifications extend it depends on the client |

#### Large Output Handling

When a host tool produces output exceeding `max_output_bytes`, HostMCP saves the full output to a file and returns a path and preview to the AI instead. This prevents large build logs or test reports from overflowing the AI's context window.

The AI receives a message like this:

```
Tool: my-build.sh
Exit Code: 0

⚠️  Output was large (N bytes) and has been saved to a file.
File: [HOST_PATH]/workspace/.sandbox/tmp/hostmcp-my-build-last.log
Use the Read or Grep tool to inspect the full output.

--- Preview (first/last 20 lines, up to 4096 bytes each) ---
...
```

> **Note:** Each tool run overwrites the previous file (`hostmcp-<toolname>-last.log`), so only the most recent output is kept.

#### Environment Variables for Host Tools

Host tools often need secrets such as API keys. Instead of exporting them in the shell that starts `hostmcp serve` (which needs a restart for every change), write them to env files on the host OS:

| File | Used by |
|------|---------|
| `~/.hostmcp/env/_common.env` | approved tools of every workspace |
| `~/.hostmcp/env/<project-id>.env` | approved tools of one workspace (the same project ID as the approved tools directory) |

The files are outside the workspace, so the AI's container cannot read them. They are read again **every time a host tool runs**, so a change takes effect on the next run without restarting `hostmcp serve`.

Manage them with `hostmcp env` on the host OS (it refuses to run inside a container):

```bash
# Save a variable for one workspace (the value is typed without echo, or piped)
hostmcp env set OPENAI_API_KEY --workspace /path/to/project
printf '%s' "$KEY" | hostmcp env set OPENAI_API_KEY --workspace /path/to/project

# Save a variable for every workspace
hostmcp env set OPENAI_API_KEY --common

# Show the files and the variable names (values are never shown)
hostmcp env list --workspace /path/to/project

# Remove a variable
hostmcp env unset OPENAI_API_KEY --workspace /path/to/project
```

`env set`/`env unset`/`env list` resolve the workspace exactly like `hostmcp tools sync` (`--config` or `--workspace`, plus `--workspace-root`). When the workspace comes from the config file as is, `set` and `unset` ask for confirmation; if stdin is not a terminal (a piped value), they fail instead, so pass `--workspace` or `--workspace-root`. `--common` needs no config or workspace and cannot be combined with `--workspace`, `--workspace-root` or `--config`. `env set` is refused when host tools are disabled or `approved_dir` is not configured (legacy mode), since the values would never be passed. It also refuses an empty value, so pressing Enter alone does not overwrite an existing value (use `env unset` to remove one). You can also edit the files by hand.

**Format:** one `NAME=VALUE` per line. Blank lines and lines starting with `#` are ignored, a leading `export ` is allowed, and CRLF line endings are accepted. One pair of matching quotes (`"` or `'`) around the value is removed; nothing else is interpreted (no escapes, no `${...}`, `#` inside a value is part of it). A line without `=`, an invalid name, a space before `=`, or the same name twice in one file is an error: **the tool is not run**, and the error shows only the file and line number. The same happens when a file exists but cannot be read (no permission, a directory, a dangling symbolic link, or not a regular file such as a named pipe); the error shows only the file and the reason. An error in `_common.env` therefore stops the tools of every workspace. `env set` always writes `NAME="value"`, so any one-line value reads back unchanged; it rewrites the file atomically and keeps the other lines. Two `env set` commands run at the same time are not locked: the last one to finish wins.

**Precedence:** inherited environment of `hostmcp serve` < `_common.env` < `<project-id>.env`. Inherited variables such as `PATH` are kept.

**Who receives the values:** only approved tools (found in the project or `_common` approved directory). Tools loaded from `staging_dirs` by `serve --dev`, tools in legacy mode, and host commands get no values from these files (they still inherit the environment of `hostmcp serve`, as before). In dev mode, a staging tool that has the same name as an approved one is the one that runs, so it gets no values.

**Masking:** every value found in the files of `~/.hostmcp/env/` is replaced in host tool and host command output, whether or not it was passed.

- **Files read:** those whose name contains `.env` — all projects, editor backups such as `_common.env~` or `x.env.bak`, and symbolic links to such files — except binary files (containing a NUL byte, such as vim swap files) and files over 1 MiB.
- **What is masked:** files are read leniently, so commented-out keys such as `# OLD_KEY=...` and values pasted without a name are included. A value of 8 bytes or more is masked wherever it appears, together with its whole `NAME=VALUE` line. A line whose "value" is only `=` or empty may be a secret pasted without a name (Base64 `QWxh...==`, Base32 `JBSW...PX=`); its "name" and whole line are masked when the "name" consists of Base64/Base32 characters and the value is only `=`, or, for an empty value, when the name has no `_` and contains a lowercase letter or a digit, or has a `_` and contains both. A value shorter than 8 bytes is not masked, and neither is its line, unless the name (8 characters or more) looks like part of a pasted secret by the same rule — e.g. `abcdEFGH12=xyz`, a secret with `=` in the middle, whose whole line is masked.
- **What stays visible:** ordinary settings with short or empty values, such as `DEBUG=true`, `PORT=8080`, `PYTHONUNBUFFERED=` or `no_proxy=`.
- **Over-masking:** every value of 8 bytes or more is masked, even if it is not a secret — `AWS_REGION=ap-northeast-1` hides `ap-northeast-1` in any output, and the same goes for URLs such as `http://localhost:3000` or paths. Keep non-secret settings out of these files (pass them as shell environment variables or tool arguments instead), so they do not get in the way when the AI reads tool output. Also: `GO111MODULE=on` is masked, and because comment lines are included, a fragment of an ordinary comment may be masked (e.g. `600 seconds` from `# timeout=600 seconds`, or the whole `well-known-setting=on` from `# well-known-setting=on`).
- **Missed by these rules:** with one `=` of padding (so the "value" is empty), a pasted URL-safe Base64 with `_` and no digit, upper case with `_` and digits, or upper-case Base32 with no digit (e.g. `ABCDEFGHIJKLMNO=`) — these look the same as an empty ordinary variable. Also, a secret with `=` in the middle is masked only in the `NAME=VALUE` form, not in other forms such as `declare -x NAME="VALUE"`.
- **Replacement:** `output_masking.replacement` (default `[MASKED]`); it never includes the variable name. This masking stays on even with `output_masking.enabled: false`, and happens before a large output is saved to a file.

**What this does not protect against:** the files are hidden from the container, not from code running on the host. Host tools run as your user, so unapproved tools (dev mode, legacy mode) can read the files themselves, and workspace code run by an approved tool (test scripts, compose files, Xcode build scripts, ...) can read the values it receives. A value printed in an altered form (Base64, URL-encoded, partial) is not masked, and files a tool writes into the workspace are not masked. Old values kept elsewhere (a backup whose name does not contain `.env`, a vim swap file) are not masked either. **Approval is the real boundary** — the same as when secrets are exported in the environment of `hostmcp serve`.

A file that grants any permission to the group or other users is warned about once in the server log (`chmod 600` it); files created by `env set` are `0600` in a `0700` directory. If the target file is a symbolic link, `env set`/`env unset` replace the link with a regular file.

### Host Commands (host_access.host_commands)

Separately from host tools, HostMCP can allow whitelisted CLI commands to be executed directly on the host OS via the `exec_host_command` MCP tool. This is disabled by default.

```yaml
host_access:
  host_commands:
    enabled: false

    # Whitelisted commands (base command → allowed argument patterns)
    # Use "*" suffix for prefix matching, e.g. "-i *" matches "-i :8080"
    whitelist:
      "df":
        - "-h"
      "free":
        - "-m"
      "lsof":
        - "-i *"

    # Deny list (overrides whitelist)
    # deny:
    #   "some-command":
    #     - "dangerous-subcommand *"

    # Dangerous mode: allowed only when exec_host_command is called with dangerously=true
    dangerously:
      enabled: false
      commands:
        "kill":
          - "*"
```

> **Server startup flag:** `hostmcp serve --host-dangerously` sets `host_access.host_commands.dangerously.enabled = true` at startup, without editing the config file. Same opt-in intent as `--dangerously`/`--dangerously-all` for `exec_dangerously`.

> **Note:** `docker`/`docker-compose` commands are not needed here — inspection/monitoring is already covered by `list_containers`, `get_logs`, `get_stats`, and `inspect_container`. For lifecycle operations (`docker-compose up/down/build`), use host tools instead (e.g. wrap them in `.sandbox/host-tools/app-up.sh`).

### Logging

Server logging is configured via CLI flags rather than the config file's `logging.level` key alone:

```bash
hostmcp serve --config hostmcp.yaml --log-level debug --log-file server.log --log-also-stdout
```

| Flag | Description |
|------|-------------|
| `--log-level` | `debug`, `info`, `warn`, or `error` |
| `--log-file` | Write logs to this file path |
| `--log-also-stdout` | Also print logs to stdout when `--log-file` is set |

### Audit Logging (audit)

Audit logs record security-relevant events (tool calls, access denials, client connections, security policy queries) as structured JSON for monitoring and compliance. Disabled by default.

```yaml
audit:
  enabled: false

  # Required when enabled is true. Always written to a file (never stdout).
  # Supports "~/" prefix for home directory expansion.
  file: "~/.hostmcp/audit.log"

  # Rotation on server startup: audit.log -> audit.log.1 -> audit.log.2 ...
  # Files beyond 'keep' are deleted. Set keep: 0 to disable rotation.
  rotation:
    keep: 3

  events:
    tool_calls: true          # exec_command, get_logs, read_file, etc.
    access_denied: true       # blocked paths, disallowed commands, permission errors
    client_connections: true  # client connect/disconnect
    security_policy: false    # get_security_policy, get_blocked_paths queries
```

Example audit log entry:

```json
{
  "time": "2024-01-15T10:30:45.123Z",
  "level": "INFO",
  "msg": "audit_event",
  "event_type": "tool_call",
  "tool": "exec_command",
  "container": "myapp-api",
  "result": "success",
  "details": {"command": "npm test", "duration_ms": 1234}
}
```

## Architecture

```
┌─────────────────────────────────┐
│ Host OS                         │
│  ┌──────────────────────────┐   │
│  │ HostMCP (Go binary)      │   │
│  │ - MCP server (HTTP/SSE)  │   │
│  │ - Security policies      │   │
│  └────────┬─────────────────┘   │
│           │ :18080               │
│  ┌────────┴─────────────────┐   │
│  │ Docker Engine            │   │
│  │  ├─ AI Sandbox            │   │
│  │  │   └─ Claude Code ─┐   │   │
│  │  ├─ app-api ←─────────┘   │   │
│  │  └─ app-db              │   │
│  └─────────────────────────┘   │
└─────────────────────────────────┘
```

## Design Philosophy

**Why doesn't HostMCP support `docker-compose up/down` or image rebuilds?**

HostMCP is built with a clear separation of responsibilities: AI observes and suggests, humans handle infrastructure changes. Access is granted in graduated levels, with each level opt-in.

### Core Design Principle

```
AI = eyes and mouth (observe, suggest)
Human = hands (execute infrastructure changes)
```

**What AI can do (by default):**
- Read logs, stats, and container information
- Execute whitelisted commands (tests, linting)
- Read files (with `blocked_paths` protection)
- Suggest changes and solutions

**What AI can do (opt-in):**
- Start/stop/restart containers (`lifecycle: true`)
- Run approved host tools (host_tools — enabled by default)
- Execute whitelisted host commands (host_commands)

**What humans do:**
- Rebuild images (`docker-compose build`)
- Recreate containers (`docker-compose up`)
- Approve host tools (`hostmcp tools sync`)
- Make infrastructure changes

### Graduated Access Model

HostMCP provides five levels of access, each more permissive than the last:

| Level | Operations | Default | Risk |
|-------|-----------|---------|------|
| **Read** | Logs, stats, inspect, file listing | Enabled | None |
| **Execute** | Whitelisted commands in containers | Enabled (moderate mode) | Low |
| **Lifecycle** | Start/stop/restart containers | **Disabled** | Medium |
| **Host tools** | Approved host tool scripts | Enabled | Medium |
| **Host commands** | Whitelisted host CLI commands | **Disabled** | High |

Lifecycle and host commands are disabled by default and require explicit opt-in via `hostmcp.yaml`. Host tools are enabled by default but require human approval (`hostmcp tools sync`) before any tool can run.

### Why Build/Recreate Remains Human-Only

#### 1. Dockerfile Changes Require Rebuilds

When a Dockerfile is modified, a simple `restart` won't reflect the changes:

```bash
# This won't apply Dockerfile changes
docker restart myapp  # still uses the old image

# What's actually needed
docker-compose build myapp
docker-compose up -d myapp
```

Container restart is useful for recovering a crashed container or applying config changes, but it cannot replace a full rebuild. HostMCP does not provide raw `docker-compose build` or `docker-compose up` as MCP tools to prevent the false assumption that restart solves everything.

> **Note:** Host tools can wrap these operations in human-reviewed scripts (e.g., `demo-build.sh`, `demo-up.sh`). This gives AI controlled access while ensuring the scripts are explicitly approved.

#### 2. Most Development Work Doesn't Need Container Operations

| Action | Solution | Container ops needed? |
|--------|----------|----------------------|
| Code changes | Hot reload / `exec npm run dev` | No |
| Config file changes | App reload command | No |
| Run tests | `exec npm test` | No |
| Check logs | `get_logs` | No |
| Container crashed | `restart_container` (opt-in) | Yes |
| Dockerfile changes | Rebuild + recreate | **Yes, by humans** |

Cases that truly require image rebuilds (Dockerfile changes, docker-compose.yml changes) are **infrastructure changes** and should go through human review.

#### 3. Risk vs. Frequency Trade-off

| Operation Level | Risk | Frequency During Development |
|-----------------|------|------------------------------|
| Reading logs/stats | None | Very high |
| Whitelisted command execution | Low | High |
| Container restart | Medium | Low |
| Build/recreate | High | Very low |

Container restart is available as opt-in for the cases where it's genuinely useful (recovering crashed containers, applying environment variable changes). Build/recreate remains human-only due to its high risk and low frequency.

#### 4. AI Investigates, Humans Act on Infrastructure

**Good workflow:**
1. AI investigates logs, stats, and error patterns
2. AI identifies the problem and suggests a solution
3. AI restarts the container if `lifecycle` is enabled and it's a simple recovery
4. For infrastructure changes, **humans** decide and execute

**Risky workflow:**
1. AI detects an error and immediately rebuilds/recreates the container
2. The build takes minutes, and the problem isn't resolved
3. Humans can't understand what changed

### About exec_command

`exec_command` lets you restrict allowed commands via whitelist:

```yaml
exec_whitelist:
  "myapp-api":
    - "npm test"
    - "npm run lint"
    - "npm run dev"  # Can restart the dev server
```

This enables:
- Running tests and linting
- Restarting development servers (via process manager)
- Health checks and debug commands

Not allowed:
- Arbitrary command execution
- File system modifications
- Network configuration changes

### Summary

HostMCP's design provides graduated access:
- **Read-only access** to container information (logs, stats, inspect)
- **Controlled command execution** via whitelists
- **File access** with `blocked_paths` protection
- **Container lifecycle** (start/stop/restart) — opt-in, disabled by default
- **Host tools** — enabled by default (requires human approval per tool)
- **Host commands** — opt-in, disabled by default
- **No image build/recreate operations** — always human-only

Each level can be enabled independently, letting you choose the right balance of AI autonomy and human control for your environment.

## Provided MCP Tools

| Tool | Description |
|------|-------------|
| `list_containers` | List accessible containers |
| `get_logs` | Get container logs |
| `get_stats` | Get resource usage statistics |
| `exec_command` | Execute whitelisted commands (`dangerously` mode supported) |
| `inspect_container` | Get detailed container information |
| `get_allowed_commands` | List whitelisted commands per container |
| `get_security_policy` | Show current security settings |
| `search_logs` | Search container logs by pattern |
| `list_files` | List files in a container directory (with blocking) |
| `read_file` | Read a file from a container (with blocking) |
| `get_blocked_paths` | Show blocked file paths |
| `restart_container` | Restart a container (requires `lifecycle: true`) |
| `stop_container` | Stop a running container (requires `lifecycle: true`) |
| `start_container` | Start a stopped container (requires `lifecycle: true`) |
| `list_host_tools` | List available host tools |
| `get_host_tool_info` | Get detailed info about a host tool |
| `run_host_tool` | Execute an approved host tool |
| `exec_host_command` | Execute a whitelisted host CLI command |

> **Dynamic capability info:** The MCP `initialize` response also includes an `instructions` field summarizing the live host tool status (enabled tools, newly staged tools awaiting approval, and tools whose staged content changed since approval), generated fresh on each connection instead of relying on this static table alone.

## Troubleshooting

### HostMCP Server Not Recognized

1. **Verify HostMCP is running on host:**
   ```bash
   curl http://localhost:18080/health
   # Should return 200 OK
   ```

2. **Check MCP configuration inside AI Sandbox:**
   ```bash
   cat ~/.claude.json | jq '.mcpServers.hostmcp'
   # Should show: "url": "http://host.docker.internal:18080/sse"
   ```

3. **Try MCP reconnect:**
   In Claude Code, run `/mcp` → select "Reconnect"

4. **Fully restart VS Code:**
   macOS: `Cmd + Q` / Windows/Linux: `Alt + F4`

### After Restarting the HostMCP Server

Restarting the HostMCP server drops SSE connections, so the AI assistant needs to reconnect:

- **Claude Code:** `/mcp` → select "Reconnect"
- **If that doesn't work:** Fully restart VS Code (Cmd+Q / Alt+F4)

### "Connection refused" Error

- Is HostMCP running on host? → `ps aux | grep hostmcp`
- Are you using `host.docker.internal` in the URL? (`localhost` won't work from AI Sandbox)
- Is port 18080 blocked by a firewall? → `lsof -i :18080`

### "Container not in allowed list"

Add the container name or pattern to `allowed_containers` in the config:
```yaml
security:
  allowed_containers:
    - "your-container-name"
```

### "Command not whitelisted"

Add the command to `exec_whitelist` in the config:
```yaml
security:
  exec_whitelist:
    "container-name":
      - "your command here"
```

## License

MIT License - See [LICENSE](LICENSE)

## Acknowledgments

- Built on [Model Context Protocol](https://modelcontextprotocol.io/)
- Docker integration via [docker/docker](https://github.com/docker/docker)
- CLI powered by [spf13/cobra](https://github.com/spf13/cobra)

---

**Note**: HostMCP provides controlled access, but use it responsibly. Always review your security settings before exposing containers to AI assistants.



## Consulting / Hire Me

Open to consulting on MCP server security and AI agent sandbox design.

- GitHub: https://github.com/YujiSuzuki
- LinkedIn: https://www.linkedin.com/in/yuji-suzuki-dev
