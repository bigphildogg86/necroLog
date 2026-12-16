# Debian Docker deployment

This deployment runs necroLog in Docker while Ollama runs directly on the
Debian host. It keeps SQLite on a persistent Docker volume, binds the dashboard
to host loopback, and does not mount any Zomboid game or archive data.

It does not expose Ollama, RCON, Prometheus, the native metrics endpoint, or
the existing exporter publicly.

## Current limitation

Local-filesystem ingestion is a later milestone, so this deployment deliberately
does not give the container access to the live deployment, save data, or archive.
When that feature is implemented, mount only the required log directories
read-only. Player and event history currently comes from the existing FTP/SFTP
source. Without FTP/SFTP configuration, necroLog starts and Ollama is available,
but the database has no players to select in the obituary preview.

Do not point the current `LOG_ARCHIVE_DIR` setting at the external archive. That
setting is a writable output directory for necroLog's FTP/SFTP archiver; leave
it empty when the existing external archive is authoritative.

## 1. Prepare Ollama for private Docker access

Ollama commonly listens on `127.0.0.1`, which a bridged container cannot
reach. Bind it only to the Docker bridge address rather than `0.0.0.0`.

Find that address:

```bash
ip -4 addr show docker0
```

It is commonly `172.17.0.1`. Create a systemd override, replacing the example
address with the address shown on your host:

```bash
sudo systemctl edit ollama
```

```ini
[Service]
Environment="OLLAMA_HOST=172.17.0.1:11434"
```

Restart Ollama and confirm that it is not listening on the public interface:

```bash
sudo systemctl daemon-reload
sudo systemctl restart ollama
ss -ltnp | grep 11434
curl http://172.17.0.1:11434/api/tags
```

The `ss` output should name only the Docker bridge address. Do not add a public
firewall rule or Docker port publication for 11434.

Confirm that `qwen3.5:9b` appears in the `/api/tags` response. If it is missing,
pull it through the bridge listener (substitute the address found above):

```bash
OLLAMA_HOST=http://172.17.0.1:11434 ollama pull qwen3.5:9b
```

Confirm access through the same host-gateway name necroLog will use:

```bash
docker run --rm \
  --add-host host.docker.internal=host-gateway \
  curlimages/curl:8.11.1 \
  http://host.docker.internal:11434/api/tags
```

## 2. Install necroLog

After the reviewed Ollama branch is pushed to a repository you control, clone
that branch explicitly (or omit `--branch` after it has been merged to the
default branch):

```bash
mkdir -p ~/docker
cd ~/docker
git clone --branch YOUR_OLLAMA_BRANCH YOUR_REPOSITORY_URL necrolog
cd necrolog
umask 077
cp deploy/debian.env.example .env
chmod 600 .env
```

Edit `.env`:

```bash
nano .env
```

At minimum, set a strong dashboard password:

```env
DASHBOARD_PASSWORD=YOUR_LONG_RANDOM_PASSWORD
```

The Ollama settings are already arranged for the host service:

```env
OBITUARY_PROVIDER=ollama
OBITUARY_MODEL=qwen3.5:9b
OLLAMA_BASE_URL=http://host.docker.internal:11434
OLLAMA_THINK=false
OLLAMA_KEEP_ALIVE=10m
OLLAMA_REQUEST_TIMEOUT=3m
OBITUARY_MAX_TOKENS=512
```

If you already have an SFTP or FTP endpoint for the Zomboid logs, configure
the corresponding `FTP_*`, `PZ_LOG_DIR`, and `PZ_LOG_TZ` values. Leave
`FTP_HOST` empty to run without ingestion for now.

## 3. Validate and start

Ask Compose to render and validate the complete configuration before creating
anything:

```bash
docker compose -f compose.debian.yml config --quiet
```

Then build and start:

```bash
docker compose -f compose.debian.yml up -d --build
docker compose -f compose.debian.yml ps
docker compose -f compose.debian.yml logs -f necrolog
```

Expected startup logging includes:

```text
obituary generation enabled provider=ollama model=qwen3.5:9b
server listening addr=:8080
```

Check the health endpoint on the server:

```bash
curl http://127.0.0.1:8080/health
```

It should return `ok`.

## 4. Open the dashboard safely

The Compose file binds necroLog to server loopback. From your workstation,
open an SSH tunnel:

```bash
ssh -L 8080:127.0.0.1:8080 YOUR_USER@YOUR_SERVER
```

Then visit `http://127.0.0.1:8080`. For permanent remote access, put an HTTPS
reverse proxy in front of the loopback listener and set `PUBLIC_BASE_URL` to
that HTTPS origin. Keep `DASHBOARD_PASSWORD` configured.

## 5. Test Ollama through necroLog

Once player data exists, open the System page, choose an obituary persona and
player, select `ollama`, and use **Preview**. Before previewing, the **Ollama
provider** panel can change the model name, maximum output tokens, request
timeout, keep-alive, and thinking mode. Saved values are stored in necroLog's
SQLite database and apply to both previews and scheduled obituaries immediately.
Use **Reset to environment defaults** to remove them. The model is a free-text
name and must already appear in `ollama list`; necroLog does not pull models.
`OLLAMA_BASE_URL` remains environment-only.

A preview calls the same provider as the scheduled obituary job but writes no
death, obituary, event, or notification row.

If generation fails, test from inside the running container:

```bash
docker compose -f compose.debian.yml exec necrolog \
  wget -qO- http://host.docker.internal:11434/api/tags
```

## Operations

View status and logs:

```bash
docker compose -f compose.debian.yml ps
docker compose -f compose.debian.yml logs --tail=200 necrolog
```

Update after pulling a reviewed revision:

```bash
git pull --ff-only
docker compose -f compose.debian.yml up -d --build
```

Stop without deleting SQLite data:

```bash
docker compose -f compose.debian.yml down
```

Do not add `--volumes` unless you intentionally want to delete the necroLog
database. This milestone does not mount or modify any Zomboid data.
