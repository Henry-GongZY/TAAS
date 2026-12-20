
<p align="center">
    <img src="assets/logo.png">
</p>

# TAAS

Telegram as a storage. Store files in a **private** Telegram group/channel through the Bot API,
and use them either with simple commands or as a mounted (FUSE) filesystem.

Files are split into chunks (default 19 MB, below the Bot API's 20 MB download limit), each
chunk is checksummed, requests are rate limited and `retry_after` from Telegram is honoured.

## Setup

1. Create a bot with @BotFather and a private group/channel; add the bot as an admin.
2. Provide credentials through the environment (never commit them):

```sh
export TAAS_TG_TOKEN=<bot token>
export TAAS_TG_CHAT_ID=<chat id, e.g. -100123456789>
```

## Usage

```sh
taas put ./report.pdf docs/report.pdf   # upload (remote name is optional)
taas ls
taas get docs/report.pdf ./copy.pdf
taas rm docs/report.pdf
taas mount ~/telegram                   # needs FUSE (fuse3); read/write
taas serve --addr 127.0.0.1:8080        # start local REST API + Web UI (serves web/dist)
```

### Web UI (Material UI)

A modern Material Design 3 web console lives in `web/` (Vite + React + TypeScript + MUI v7):

```sh
cd web && npm install && npm run build  # build static bundle to web/dist
taas serve --demo                       # preview with in-memory mock data (no Telegram token needed)
```

For frontend development with hot reload, run `taas serve --demo` and `npm run dev` in `web/` (Vite proxies `/api` to `127.0.0.1:8080`).

The index (file name -> chunk map) lives in `~/.taas/index.json` (`--index`). **Back it up**:
without it the chunks on Telegram cannot be turned back into files.

Writes through the mount are buffered in a local temp file and uploaded when the file is closed,
so many small writes cost a single upload.

## Client-side encryption (optional, off by default)

When enabled, every new chunk is encrypted with AES-256-GCM (fresh random nonce per chunk)
*before* it is sent, so Telegram only ever stores ciphertext. Tampering or a wrong key is
detected on read.

```sh
taas keygen                 # writes ~/.taas/key (mode 0600). BACK IT UP: no key = no data.
```

Turn it on with any of the following (later sources override earlier ones):

| Source | Setting |
|---|---|
| Config file `~/.taas/config.json` (`--config`) | `{"encrypt": true, "key_file": "/home/me/.taas/key"}` |
| Environment | `TAAS_ENCRYPT=1`, `TAAS_KEY_FILE=<path>` or `TAAS_ENCRYPTION_KEY=<64 hex chars>` |
| Flags | `--encrypt` / `--encrypt=false`, `--key-file <path>` |

Switching is always safe: each chunk records whether it is encrypted. With encryption off,
new files are stored in plaintext; previously encrypted files stay readable as long as a key is
still configured (keep `key_file` set), otherwise reading them fails with a clear error.
Plaintext files uploaded before enabling encryption remain readable.

What is *not* hidden: chunk sizes (and so the approximate file size) and upload times are visible
to Telegram. File names are not sent to Telegram in plaintext-readable form only if you consider
the chunk names opaque; they are kept in your local index.

## Development

```sh
go test -race ./...    # includes real FUSE mounts (skipped when FUSE is unavailable)
```

Work happens on `dev/*` branches; CI (gofmt, `go mod tidy`, vet, build, race tests) must pass before merging to `main`.
