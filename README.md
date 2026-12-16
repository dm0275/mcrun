# MC Run

`mcrun` is a Minecraft server manager with a web dashboard, an HTTP API, and a command-line interface. It runs Vanilla, Forge, and Fabric servers in Docker containers using images from [`minecraft-server-docker`](https://github.com/dm0275/minecraft-server-docker).

## Features

- **Web dashboard** for creating, starting, stopping, and configuring servers and sending console commands over RCON.
- **HTTP API** for managing servers from scripts and other tools.
- **CLI** for running and managing servers from a terminal.
- **Mod management** for searching Modrinth, uploading local JARs, and managing bundled Prism mods.

## Run the dashboard with Docker

With Docker Compose and `make` installed, run this from the repository root to build and start the dashboard and API. [Install Docker](https://docs.docker.com/get-docker/)

```bash
make rebuild
```

Open `http://localhost:8080` and use **New server** to provision a world or import a Prism Launcher ZIP. The service publishes the dashboard on loopback and manages Minecraft containers through the host's Docker socket. Only give trusted users access to this dashboard.

- Set `MCRUN_DIR` to an absolute host path to use a data directory other than `~/.mcrun`. Compose mounts it at the same path inside the dashboard container so Minecraft containers can open the generated world and mod mounts.
- Set `MCRUN_WEB_PORT` to change the dashboard port. Set `MCRUN_DOCKER_SOCKET` if your Docker daemon uses a different local Unix socket.
- Each world's **Overview** shows the Minecraft connection address using its published game port. The address uses the dashboard's hostname by default. Set `MCRUN_GAME_HOST` to the hostname or IP players use when it differs from the dashboard's hostname.
- Open **Logs** to see the latest 200 lines of the world's container output, even with RCON disabled. Choose 50 to 1,000 lines, refresh manually, or copy the displayed text. Auto-refresh runs every five seconds for an active server while the tab is visible. Scroll up to pause it and choose **Jump to latest** to resume. Logs may include player chat and IP addresses, so review them before sharing.
- The RCON console reaches published Minecraft ports through `host.docker.internal`. Set `MCRUN_RCON_HOST` if your Docker host uses a different address.

Run `make` to list the available targets. Use `make build` to build the image, `make restart` to restart the dashboard with its current image and settings, and `make rebuild` to apply source or Compose changes. Use `make logs` to follow logs or `make status` to check the container. `make stop` stops the dashboard and `make down` also removes its container. Manage Minecraft containers through the dashboard or the `mcrun` CLI. [Docker architecture](docs/docker-architecture.md)

### Deploy a published image

From the repository root on the Docker host, supply the release tag and replace `YOUR_DOCKER_HOST_IP` with an IP address assigned to that host and reachable from your browser. The deploy configuration requires Docker Compose 2.24.4 or later. [Compose port overrides](https://docs.docker.com/desktop/features/vmm/performance-checks/compose-startup/)

```bash
make deploy TAG=v0.6.0 MCRUN_BIND_IP=YOUR_DOCKER_HOST_IP
make status
```

Open `http://<host-ip>:<web-port>` using the bind address and `MCRUN_WEB_PORT`, which defaults to `8080`. You can store `MCRUN_BIND_IP` in the repo's `.env` file for future deployments. The deployment uses the same `MCRUN_DIR` and other Compose settings. Use `make deploy` with the desired release tag when upgrading or rolling back. If you previously started the dashboard with `docker run`, stop that container before starting the Compose deployment and reuse its data directory and web port.

### Connect a reverse proxy on the same Docker host

Start the proxy stack first so its network exists. Pass the network name to Make each time you run `deploy`, `up`, or `rebuild`, or export it in your shell. Make selects [compose.proxy.yaml](compose.proxy.yaml) before Compose reads `.env`, so setting the network name in `.env` alone has no effect.

```bash
make deploy TAG=v0.9.0 MCRUN_BIND_IP=127.0.0.1 MCRUN_PROXY_NETWORK=lan_proxy
```

Use `http://mcrun:8080` as the proxy upstream for both the dashboard and API. The example binds the host port to loopback. Keep your existing LAN bind IP if you also want direct access. The proxy always uses container port 8080, even when `MCRUN_WEB_PORT` changes.

Only the dashboard joins the proxy network. Use a trusted network because other containers on it can reach the management API. Game ports and LAN discovery settings stay unchanged. To return to standalone mode, unset `MCRUN_PROXY_NETWORK` and redeploy with the desired bind IP.

### Test the application

Use Go and Node.js 24 on macOS or Linux. From the repository root, run the Go tests, install the locked UI dependencies and [install Chromium for Playwright](https://playwright.dev/docs/browsers).

```bash
go test -mod=readonly ./...
cd ui
npm ci
npx playwright install chromium
npm test
npm run test:integration
```

`npm test` runs the API client unit tests and the Vite browser suite with mocked API responses. Run `npm run test:unit` for the client tests alone. The Node coverage report measures only `ui/src/api.ts`.

`npm run test:integration` builds the production dashboard and serves it from the Go HTTP handler on a temporary loopback port. Chromium exercises creation, a rejected port conflict, refresh, stop, start and deletion. The test uses a temporary data directory and a simulated Docker CLI. It needs no Docker daemon or Minecraft installation.

### Required checks

For pull requests to `main` and pushes to `main`, `All checks passed` requires the Gradle build, Go validation, frontend and security jobs to succeed. The frontend job runs both test commands above. Go validation runs vet with the integration harness enabled and tests the regular suite with race detection. To reproduce the Go checks from the repository root, run

```bash
go vet -mod=readonly -tags=integration ./...
mkdir -p build
go test -mod=readonly -race -count=1 -coverpkg=./... -coverprofile=build/go-coverage.out ./...
go tool cover -func=build/go-coverage.out
```

The CI summary shows overall Go statement coverage. The Go and frontend logs contain the function breakdown and API client coverage respectively. Coverage is reported for comparison without a minimum percentage.

### Publish the dashboard image

A Docker release starts with a version increase in `build.gradle.kts`, for example from `0.5.0` to `0.6.0`. After the bump reaches `main` and required checks pass, GitHub Actions builds and verifies a Linux amd64 and arm64 image without Docker Hub credentials. Review the source, changes and digest in the run summary before approving the `docker-production` deployment.

Configure `DOCKER_USERNAME` and `DOCKER_TOKEN` as **environment secrets** in `docker-production`. Restrict the environment to the `main` branch and require review. Use a [Docker Hub access token](https://docs.docker.com/security/access-tokens/personal-access-tokens/) with read and write permissions. The approved job rechecks the saved image and release state before signing in. It verifies the version tag before pointing `latest` at the same digest. Pin the version tag to control when a deployment upgrades.

If publication fails partway through, rerun the failed job within the image artifact's seven-day retention period and review the deployment again. Reuse the same build. A different digest for an existing version stops publication.

To push a specific tag manually from a workstation, sign in to Docker Hub and select a Buildx builder that supports both platforms. GitHub Actions manages the `latest` release tag. Set `MCRUN_IMAGE` to push to a different repository. [Docker multi-platform builds](https://docs.docker.com/build/building/multi-platform/)

```bash
docker login --username dm0275
make docker-push TAG=v0.6.0
```

## Use the CLI

Download the binary for your operating system and architecture and save it as `mcrun`. With Docker running, make the binary executable and start a server. [mcrun releases](https://github.com/dm0275/mcrun/releases)

```bash
chmod +x ./mcrun
./mcrun forge start --version forge-1.20.1 --world-name my-forge-world
```

Run `./mcrun --help` for the available commands and flags.

### Listing servers

Use the CLI to see which worlds exist under the mcrun home directory:

```bash
./mcrun servers list
```

The CLI and API share the same server inventory. The list shows each world's runtime status, type, version, mod count, Compose status, and filesystem path when that information is available.

## LAN discovery on Linux

LAN discovery defaults to off on every OS. Managed discovery is available only on native Linux Docker Engine. To enable it, add this to the deployment's `.env` file before starting or redeploying the dashboard.

```dotenv
MCRUN_LAN_DISCOVERY=compose
```

Once enabled, **Show in LAN Games** is checked by default for each world. Start a world through mcrun and open **Multiplayer** from a Minecraft Java client on the same LAN. The world appears after its published game port answers a Minecraft status request. Change the setting under the world's **Settings** to show or hide the world while the game keeps running.

On a published-image deployment, the announcer uses `MCRUN_BIND_IP` by default. Set `MCRUN_LAN_IP` to choose a different IPv4 address on the Docker host. A source build uses the host's default IPv4 route unless `MCRUN_LAN_IP` is set. To turn discovery off for the deployment, remove `MCRUN_LAN_DISCOVERY` or set it to `off`, then rerun `make deploy` or `make rebuild`.

`make deploy`, `make up`, and `make rebuild` manage one host-networked `mcrun-lan-announcer` container alongside the dashboard. It reads the dashboard's world inventory and staggers announcements across the ready ports. Each world stores its own discovery preference. On upgrade, the dashboard retires the old per-world announcers before serving the shared inventory. [Docker host networking](https://docs.docker.com/engine/network/drivers/host/)

## HTTP API

The Docker dashboard serves the API on the same port under `/api`. For example, list your servers with `curl http://localhost:8080/api/servers`.

To start the API directly, run the Go binary with the `api` subcommand.

```bash
./mcrun api --host 127.0.0.1 --port 8080
```

Pass `--ui-dir` with the path to a built dashboard to serve it from the same process. The examples below use the standalone API paths. When using the dashboard deployment, prefix each path with `/api`.

### `GET /healthz`

Simple liveness probe.

```bash
curl http://127.0.0.1:8080/healthz
```

```json
{"status":"ok"}
```

### `POST /servers`

Create (or start) a Minecraft server. Only `worldName` is required. Other fields use the defaults for the selected `type` (`vanilla`, `forge`, or `fabric`).

For new worlds, omit `port` or `rconPort` or pass `"auto"` to choose the first available TCP port starting at `25565` for gameplay and `25575` for RCON. Auto skips saved assignments and TCP ports published by running Docker containers. RCON gets a port when enabled. Pass a numeric port string to choose a specific port. The dashboard defaults to **Auto** for both fields, and ports assigned to worlds stay reserved when they stop.

Server images must come from `dm0275/minecraft-server`. Use `version` to select a published tag. Entries in `mountDirs` are relative to the server directory, and all bind-mount sources must resolve under `MCRUN_DIR`. These restrictions also apply when starting a saved server.

Keep `MCRUN_DIR`, each server's top-level directory, Compose files, metadata and temporary staging directories writable only by trusted host administrators and mcrun. Give game containers write access only to their configured bind sources. The provisioning lock coordinates the dashboard and CLI. It cannot prevent other processes from changing files inside mounts. Pause external writers during updates and restores, particularly for shared folders or managed JARs.

Keep Compose files and `metadata.json` as regular files. Updates reject symbolic links and preserve the permission bits of existing regular files. Shared bind sources can still use links that resolve under `MCRUN_DIR`.

The configured Go toolchain uses [directory-relative filesystem operations](https://pkg.go.dev/os#Root) for Compose and metadata updates, directory creation, ZIP extraction, mount publication and managed JAR moves. Builds with Go versions before 1.25 use path checks that require stable directories during these operations. A failed mod rollback can leave a `.managed-mods-*` recovery directory in the server directory. Check the reported path and compare its files with the active and disabled mods before cleaning it up.

```bash
curl -X POST http://127.0.0.1:8080/servers \
  -H 'Content-Type: application/json' \
  -d '{
        "worldName": "my-forge-world",
        "type": "forge",
        "version": "forge-1.20.1",
        "maxMemory": "4G",
        "enableCmdBlock": true,
        "mountDirs": ["resourcepacks"]
      }'
```

Typical response:

```json
{
  "status": "starting",
  "type": "forge",
  "worldName": "my-forge-world"
}
```

Common error responses:

| HTTP Code | Description                            |
|-----------|----------------------------------------|
| 400       | Invalid JSON or unsupported server type |
| 500       | Directory/compose generation failures   |

### `POST /servers/{worldName}/stop`

Stops a running server without deleting any files.

```bash
curl -X POST http://127.0.0.1:8080/servers/my-forge-world/stop
```

Responses:

```json
{
  "status": "stopping",
  "worldName": "my-forge-world"
}
```

Error responses include:

| HTTP Code | Description                    |
|-----------|--------------------------------|
| 404       | Compose file not found for world |
| 500       | Docker compose stop failure     |

### `DELETE /servers/{worldName}`

Deletes the server identified by `worldName`. The API attempts to stop the server first and then removes the entire world directory along with the generated compose file.

```bash
curl -X DELETE http://127.0.0.1:8080/servers/my-forge-world
```

Responses:

```json
{
  "status": "deleted",
  "worldName": "my-forge-world"
}
```

Error responses include:

| HTTP Code | Description                    |
|-----------|--------------------------------|
| 404       | Server directory not found      |
| 500       | Stop/delete failure             |

### `POST /servers/{worldName}/start`

Starts an existing server (using its Docker compose file).

```bash
curl -X POST http://127.0.0.1:8080/servers/my-forge-world/start
```

Responses:

```json
{
  "status": "starting",
  "worldName": "my-forge-world"
}
```

Error responses include:

| HTTP Code | Description                    |
|-----------|--------------------------------|
| 404       | Compose file not found for world |
| 500       | Docker compose start failure    |

### `GET /servers`

Lists provisioned servers under `MCRUN_DIR` (defaults to `~/.mcrun`). A server is listed when its directory has server metadata or a corresponding saved Compose file. Add exact directory names to `$MCRUN_DIR/.mcrunignore`, one per line, to hide them from the dashboard and `mcrun servers list`. Blank lines and lines starting with `#` are skipped. Hidden servers keep their assigned ports.

```bash
curl http://127.0.0.1:8080/servers
```

Response:

```json
[
  {
    "worldName": "my-forge-world",
    "path": "/path/to/mcrun-data/my-forge-world",
    "status": "running",
    "hasCompose": true,
    "metadata": {
      "worldName": "my-forge-world",
      "type": "forge",
      "version": "forge-1.20.1",
      "port": "25565",
      "mods": [
        {
          "source": "modrinth",
          "name": "Example",
          "fileName": "example-2.0.jar",
          "modrinth": { "projectId": "example", "versionId": "release2", "version": "2.0" }
        }
      ],
      "createdAt": "2024-07-15T17:00:00Z",
      "updatedAt": "2024-07-15T17:05:00Z"
    }
  }
]
```

### `GET /servers/{world}/logs?tail=200`

Returns the current Minecraft container's output as plain text. The optional `tail` parameter accepts integers from 1 to 1,000 and defaults to 200. If the output exceeds 512 KiB, the response keeps the newest bytes and includes `X-Logs-Truncated: true`.

```bash
curl 'http://127.0.0.1:8080/servers/my-forge-world/logs?tail=200'
```

An exited container can still show startup errors. Stopping a server through mcrun removes its container, and mcrun keeps no log history across stops or restarts. The API returns `204` when the world has no matching container, `404` for unknown or hidden worlds, `400` for invalid line counts, and `503` if Docker cannot read the logs.

## Mod Management

Choose **Add mods** in **New server** or open an existing server’s **Mods** tab. Forge and Fabric servers use the same mod manager in both places.

- **Modrinth** — Search by name or paste a Modrinth project URL. Choose **Versions** to see files for the server’s loader and Minecraft version. The newest compatible release is preselected. You can explicitly choose a prerelease. mcrun pins the selected version and checks the downloaded JAR against its published SHA-512 digest. No API key is needed.
- **Upload files** — Drop one or more local `.jar` files or choose **Browse files**. mcrun checks the archive and rejects obvious loader mismatches. Check local mods for game version and server compatibility yourself.
- **CurseForge (deferred)** — Search, ID-based downloads, manifest imports and API key configuration are unavailable. Previously installed JARs remain manageable. You can upload a trusted JAR you already have.

Choose **Add** to review the selection, then **Create server** or **Save changes** to install it. Local files stay in the browser until you submit. You can disable, re-enable or remove managed JARs. Disabling keeps a copy outside the active `mods/` folder. Files copied directly into `mods/` remain unmanaged. On a running server, choose **Restart now** or **Later**. Changes take effect at the next start.

Only install trusted mods. JARs execute code on the server. Add required dependencies separately and check **Logs** for loading errors. The default limit is 128 MiB per JAR, configurable with `MCRUN_MOD_MAX_UPLOAD_MIB` (1–512 MiB). An upload request can contain up to 100 files and 512 MiB including form data.

### Mod API

- `GET /mods/modrinth/search?q=example&loader=forge&gameVersion=1.20.1` returns matching projects.
- `GET /mods/modrinth/versions?projectId=example&loader=forge&gameVersion=1.20.1` lists compatible versions. Use the project and version IDs in `mods` as shown in the server response above.
- `POST /servers` and `PATCH /servers/{world}` accept JSON or a multipart form with a JSON `config` field and repeated `files` fields for local JARs. Browser uploads send `X-Mcrun-Upload: 1`.
- On PATCH, omit `mods` to keep the managed selection and append uploads. If supplied, `mods` is the full desired managed list before new uploads. Provide the server’s latest `updatedAt` as `expectedUpdatedAt` to reject stale edits with HTTP 409. Bundled Prism toggles use `disabledPrismMods` separately.

### Import a Prism Launcher instance

Open **New server**, choose **Import Prism Launcher ZIP**, and select a native Prism export with its mods folder included. Review the bundled JARs and deselect client-only mods. **Folders to mount** lists directories directly under the exported `minecraft/` or `.minecraft/` folder. The preview selects `config/`, `defaultconfigs/`, and `kubejs/` when present. Each selected folder is copied with its contents and mounted at its original path.

Prism import creates a fresh world for **Minecraft 1.20.1 with Forge**. The default image uses Forge **47.3.6**. The import preview warns when the instance requests a different Forge build.

ZIP uploads default to **2 GiB**. Set `MCRUN_PRISM_MAX_UPLOAD_MIB` to override the cap in MiB, such as `1024` for 1 GiB. Archives are checked against a separate 2 GiB expanded-size limit and 20,000-entry limit. Unused uploads expire after 30 minutes.

For an imported server, open **Mods** and choose **Disable** or **Enable** on a bundled Prism JAR. Save and restart the server to apply the change.

### Add a server folder

Open **Edit server config → Folders**, enter a path relative to the server folder, and click **Add folder**. Add an optional ZIP to copy its contents into a new folder, or leave the ZIP field blank to mount an existing folder or create an empty one. Restart the server to apply the mount. Folder ZIPs use the same upload and expansion limits as Prism ZIPs.

## Web UI (development)

The React dashboard lives in `ui/`. Use Node.js 24 to match CI and the Docker build. During development, Vite proxies dashboard requests to the Go API.

```bash
cd ui
npm ci        # installs the locked dependencies
npm run dev   # starts Vite on http://localhost:5173
```

Make sure the API (`./mcrun api --host 127.0.0.1 --port 8080`) is running so the UI can reach it via the dev server proxy (`/api` → `127.0.0.1:8080`).

Start the API and Vite together from the repo root with a JDK, Go, and Node.js available:

```bash
./gradlew dev
```

Open `http://localhost:5173`. The task installs the UI dependencies if needed. Press `Ctrl+C` to stop the API and Vite. Minecraft containers can be managed separately from the dashboard or CLI.

Vite listens on loopback by default. For development over a LAN or through a reverse proxy, set `MCRUN_DEV_HOST` to the interface address to listen on and `MCRUN_DEV_HMR_HOST` to the hostname the browser uses for hot reload, if needed. Export these variables in your shell or add them to `.local/.env.development` at the repository root.

## Build the Go binary from source

The Go binary provides both the CLI and the HTTP API. Building it from source requires the following tools.

- [Golang](https://golang.org/doc/install)
- [Docker](https://docs.docker.com/get-docker/)
- A supported JDK, such as Java 21 or 25, for the bundled Gradle wrapper

1. Clone the repository:

   ```bash
   git clone https://github.com/dm0275/mcrun.git 
   ```

2. Build the binary using Gradle:

   ```bash
   ./gradlew build
   ```

3. The built binary will be available in the `build` directory:

   ```bash
   ./build/mcrun-<os>-<arch>
   ```
