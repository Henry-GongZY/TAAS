<p align="center">
  <img src="assets/logo.png" alt="TAAS Logo" width="140" />
</p>

<h1 align="center">TAAS</h1>

<p align="center">
  <strong>Telegram As A Storage</strong> — Turn a private Telegram group, channel, or Saved Messages into a chunked, optionally encrypted file store with CLI, FUSE mount, and a Material Design 3 Web UI.
</p>

<p align="center">
  <a href="https://github.com/Henry-GongZY/TAAS/actions/workflows/ci.yml"><img src="https://github.com/Henry-GongZY/TAAS/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26" />
  <img src="https://img.shields.io/badge/Web_UI-React_19_+_MUI_v7-1976D2?logo=react&logoColor=white" alt="React 19 + MUI v7" />
  <img src="https://img.shields.io/badge/Encryption-AES--256--GCM-2E7D32" alt="AES-256-GCM" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MITNC--1.1-F57C00" alt="License: MITNC-1.1" /></a>
</p>

---

## Features

- **Dual Telegram Backends**
  - **Bot API** — simple setup with a bot token and private group/channel (19 MB default chunks, below the 20 MB Bot API download limit, with rate limiting and `retry_after` backoff).
  - **MTProto (Telethon `.session`)** — pure Go via [`gotd/td`](https://github.com/gotd/td) + read-only SQLite loading (no CGO). Reuses a persistent connection with automatic `FLOOD_WAIT` retry, supports **Saved Messages (`me`)**, basic/supergroups, archived chats, `socks5://` / `http://` proxies, and chunks well beyond the 20 MB Bot API ceiling.
- **Chunked & Verified Storage** — splits files into fixed-size chunks with per-chunk MD5 integrity verification and an in-memory LRU cache.
- **Optional Client-Side Encryption** — AES-256-GCM with a fresh random 96-bit nonce per chunk (`TAS1` envelope). Encryption state is recorded per chunk so toggling encryption is always safe.
- **Three Interfaces**
  - **CLI** — `put`, `get`, `ls`, `rm`, `keygen`, `whoami`, `chats`.
  - **FUSE Filesystem** — read/write mount on POSIX systems (`fuse3`), buffering writes locally and uploading on close.
  - **Web Console & REST API** — modern React + TypeScript + MUI v7 frontend served directly by `taas serve`, including a zero-config `--demo` mode.

## Architecture

```text
  CLI / FUSE Mount / Web UI (React + MUI)
                    │
                    ▼
             FileController
       (chunking · MD5 · LRU cache · index.json)
                    │
                    ▼
            EncryptedStorage
          (optional AES-256-GCM)
                    │
          ┌─────────┴─────────┐
          ▼                   ▼
   TelegramStorage      MTProtoStorage
     (Bot API)        (Telethon .session)
```

## Quick Start

### Build from Source

```sh
# Go CLI / server
go build -o taas ./cmd/cli

# Web UI bundle (optional, served by `taas serve`)
cd web && npm install && npm run build
```

### Option 1: Bot API Backend

1. Create a bot with `@BotFather` and a private group/channel; add the bot as an admin.
2. Export credentials:

```sh
export TAAS_TG_TOKEN=<bot-token>
export TAAS_TG_CHAT_ID=<chat-id, e.g. -100123456789>
```

### Option 2: MTProto Backend (Telethon `.session`)

Use an existing Telethon SQLite `.session` file **read-only** (your session file is never modified). Obtain `api_id` and `api_hash` from [my.telegram.org](https://my.telegram.org).

```sh
export TAAS_TG_SESSION=/path/to/tg.session
export TAAS_TG_API_ID=<api_id>
export TAAS_TG_API_HASH=<api_hash>
export TAAS_TG_CHAT_ID=me                        # "me" (Saved Messages) or group/channel ID
export TAAS_TG_PROXY=socks5://127.0.0.1:1080     # optional: socks5:// or http:// (falls back to ALL_PROXY / HTTPS_PROXY / HTTP_PROXY)

taas whoami                                      # verify login without uploading anything
taas chats                                       # list accessible groups/channels and IDs (including archived)
```

> When `TAAS_TG_SESSION` or `TAAS_TG_BACKEND=mtproto` is set, TAAS automatically selects the MTProto backend; otherwise it uses the Bot API backend.

## Usage

### CLI

```sh
taas put ./report.pdf docs/report.pdf   # upload (remote name is optional)
taas ls                                 # list stored files
taas get docs/report.pdf ./copy.pdf     # download and verify checksums
taas rm docs/report.pdf                 # delete remote chunks and index entry
taas whoami                             # verify MTProto session login
taas chats                              # list accessible MTProto chats/channels and IDs
taas mount ~/telegram                   # mount read/write FUSE filesystem (Linux/macOS)
taas serve --addr 127.0.0.1:8080        # start local REST API + Web UI
```

### Web UI

Preview instantly without any Telegram credentials using the in-memory mock backend:

```sh
taas serve --demo
```

For frontend development with hot reload, run `taas serve --demo` alongside `npm run dev` inside `web/` (Vite proxies `/api` to `127.0.0.1:8080`).

> [!IMPORTANT]
> The local index (`~/.taas/index.json`, override with `--index`) maps logical file names to remote Telegram chunks. **Back it up**: without it, chunks stored on Telegram cannot be reassembled into files.

Use one TAAS process per index. Commands, mounts and the web server hold an exclusive OS lock on a sibling `.lock` file until close. Stop the server or unmount before running a separate CLI command against that index. The empty lock file can remain after exit. Do not remove it while TAAS is running. Use a local filesystem with working file locks and atomic rename.

## Client-Side Encryption

Encryption is optional and **off by default**. When enabled, every newly uploaded chunk is encrypted locally with AES-256-GCM before leaving your machine.

```sh
taas keygen    # writes ~/.taas/key (mode 0600 on POSIX). Back it up!
```

Configure it via any source below (later sources override earlier ones):

| Source | Setting |
| --- | --- |
| Config file `~/.taas/config.json` (`--config`) | `{"encrypt": true, "key_file": "/path/to/key"}` |
| Environment variables | `TAAS_ENCRYPT=1`, `TAAS_KEY_FILE=<path>`, or `TAAS_ENCRYPTION_KEY=<64 hex chars>` |
| CLI flags | `--encrypt` / `--encrypt=false`, `--key-file <path>` |

- **Safe toggling**: each chunk stores its encryption scheme (`enc`). Plaintext files uploaded before enabling encryption remain readable, and previously encrypted files remain readable with encryption off as long as the key is still configured.
- **Metadata visibility**: chunk sizes (approximate file sizes) and upload timestamps remain visible to Telegram. File names stay in your local index.

## Environment Variables

| Variable | Backend | Description |
| --- | --- | --- |
| `TAAS_TG_TOKEN` | Bot API | Bot token from `@BotFather` |
| `TAAS_TG_CHAT_ID` | Both | Target chat/channel ID (defaults to `me` for MTProto) |
| `TAAS_TG_SESSION` | MTProto | Path to Telethon SQLite `.session` file (read-only) |
| `TAAS_TG_API_ID` | MTProto | Telegram `api_id` (fallback: `TG_API_ID`, `TELEGRAM_API_ID`) |
| `TAAS_TG_API_HASH` | MTProto | Telegram `api_hash` (fallback: `TG_API_HASH`, `TELEGRAM_API_HASH`) |
| `TAAS_TG_PROXY` | MTProto | Optional `socks5://host:port` or `http://host:port` proxy URL |
| `TAAS_ENCRYPT` | All | Enable/disable encrypting new chunks (`1`/`true`/`0`/`false`) |
| `TAAS_KEY_FILE` | All | Path to hex-encoded 32-byte encryption key file |
| `TAAS_ENCRYPTION_KEY` | All | 64-character hex encryption key directly |

## Development

```sh
# Go tests (includes real FUSE mounts when fuse3 is available)
go test -race ./...

# Frontend typecheck & build
cd web && npm run typecheck && npm run build
```

> Work happens on `dev/*` branches. CI (`gofmt`, `go mod tidy`, `go vet`, build, `-race` tests with FUSE, and frontend typecheck/build) must pass before merging to `main`.

## License

This project is licensed under the **MIT + No Capture License (MITNC-1.1)** (`SPDX-License-Identifier: LicenseRef-MITNC-1.1`, Source-Available License). See [LICENSE](LICENSE) for full terms.
