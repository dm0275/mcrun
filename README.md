# MC Run

`mcrun` is a command-line interface (CLI) utility for creating Minecraft servers. 
The servers are run inside Docker containers and use images built by the [`minecraft-server-docker`](https://github.com/dm0275/minecraft-server-docker) repository.

## Features

- **Easy Server Creation**: Quickly spin up Minecraft servers using Docker images.
- **Customizable**: Pass in server configurations and manage multiple instances with ease.
- **HTTP API**: Launch an API layer and drive server lifecycle actions from other tools or a UI.
- **Managed Mods**: Continue dropping mods into `modsDir` manually or have `mcrun` fetch them straight from CurseForge.

## Prerequisites
* [Docker](https://docs.docker.com/get-docker/)

## Installation & Usage

To use `mcrun`, you can download the built binaries from the latest release.

1. Download the binary:

   ```bash
   curl -L -o mcrun https://github.com/dm0275/mcrun/releases/download/<version>/mcrun-<os>-<arch>
   
   # Example
   curl -L -o mcrun https://github.com/dm0275/mcrun/releases/download/v0.0.2/mcrun-darwin-amd64
   ```

2. Make the binary executable:

   ```bash
   chmod +x mcrun
   ```

3. Run the CLI to create a new Minecraft server:

   ```bash
   ./mcrun forge start --version forge-1.20.1 --world-name <world_name>
   ```

This command will pull the appropriate Docker image and create a new Minecraft server instance.


### Available Commands

```
mcrun is a command-line interface (CLI) utility for creating Minecraft servers.

Usage:
  mcrun [command]

Available Commands:
  api         Start the HTTP API server.
  fabric      Configures a Minecraft Fabric server instance.
  forge       Configures a Minecraft Forge server instance.
  help        Help about any command
  servers     Manage Minecraft servers.
  setup       Setup Minecraft server directory structure Forge server
  vanilla     Configures a Minecraft server (vanilla) instance.
  version     Display the current version of the mcrun CLI.
```

### Listing servers

Use the CLI to see which worlds exist under the mcrun home directory:

```bash
./mcrun servers list
```

The output shows runtime status (running/stopped), type, version, mod count, compose status, and filesystem path for every world. Each server directory contains a `metadata.json` file that stores this information and is reused by the API listing endpoint.

## HTTP API

Launch the API server with:

```bash
./mcrun api --host 127.0.0.1 --port 8080
```

Once running, the following endpoints are available:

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
          "source": "curseforge",
          "curseforge": { "projectId": 238222, "gameVersion": "1.20.1" }
        }
      ],
      "createdAt": "2024-07-15T17:00:00Z",
      "updatedAt": "2024-07-15T17:05:00Z"
    }
  }
]
```

## Mod Management

You can keep copying `.jar` files directly into the server’s `mods` folder, or you can ask `mcrun` to download them from CurseForge during provisioning.

1. Create a CurseForge API key and set it as an environment variable:

   ```bash
   export CURSEFORGE_API_KEY=<your-key>
   ```

2. Include one or more `projectID[@gameVersion]` entries when starting servers from the CLI. If you omit `@gameVersion`, `mcrun` infers it from the server version (e.g., `forge-1.20.1` ⇒ `1.20.1`) and selects the newest compatible file. 

   ```bash
   ./mcrun forge start \
     --world-name my-forge-world \
     --curseforge-mod 238222@1.20.1 \
     --curseforge-mod 306612
   ```

3. Or supply mods via the API:

   ```json
   {
     "worldName": "my-forge-world",
     "type": "forge",
     "mods": [
       {
         "source": "curseforge",
         "curseforge": { "projectId": 238222, "gameVersion": "1.20.1" }
       }
     ]
   }
   ```

Existing mods inside the `mods` directory are left untouched; remote downloads are only added if the target file is missing. Downloaded files are cached under `~/.mcrun/cache/mods` and hard-linked (or copied) into each world, so repeated server creations reuse the cached artifacts.

### Import a Prism Launcher instance

In **Create New Server**, choose **Import Prism Launcher ZIP** and select a native Prism export with its mods folder included. Review the bundled JARs and deselect client-only mods. **Folders to mount** lists directories directly under the exported `minecraft/` or `.minecraft/` folder. The preview selects `config/`, `defaultconfigs/`, and `kubejs/` when present. Each selected folder is copied with its contents and mounted at its original path.

Prism import creates a fresh world for **Minecraft 1.20.1 with Forge**. The default image uses Forge **47.3.6**. The import preview warns when the instance requests a different Forge build.

ZIP uploads default to **2 GiB**. Set `MCRUN_PRISM_MAX_UPLOAD_MIB` to override the cap in MiB, such as `1024` for 1 GiB. Archives are checked against a separate 2 GiB expanded-size limit and 20,000-entry limit. Unused uploads expire after 30 minutes.

For an imported server, open **Edit server config** and uncheck any JAR under **Bundled Prism mods**. Save and restart the server to apply the change. Recheck the JAR to restore it on the next start.

### Add a server folder

Open **Edit server config → Mounted folders**, enter a path relative to the server folder, and click **Add folder**. Add an optional ZIP to copy its contents into a new folder, or leave the ZIP field blank to mount an existing folder or create an empty one. Restart the server to apply the mount. Folder ZIPs use the same upload and expansion limits as Prism ZIPs.

## Run the dashboard with Docker

From the repo root, build and start the dashboard and API together:

```bash
make rebuild
```

Open `http://localhost:8080`. The service publishes the dashboard on loopback and manages Minecraft containers through the host's Docker socket. Only give trusted users access to this dashboard.

- Set `MCRUN_DIR` to an absolute host path to use a data directory other than `~/.mcrun`. Compose mounts it at the same path inside the dashboard container so Minecraft containers can open the generated world and mod mounts.
- Set `MCRUN_WEB_PORT` to change the dashboard port. Set `MCRUN_DOCKER_SOCKET` if your Docker daemon uses a different local Unix socket.
- The RCON console reaches published Minecraft ports through `host.docker.internal`. Set `MCRUN_RCON_HOST` if your Docker host uses a different address.

Run `make` to list the available targets. Use `make build` to build the image, `make restart` to restart the dashboard with its current image and settings, and `make rebuild` to apply source or Compose changes. Use `make logs` to follow logs or `make status` to check the container. `make stop` stops the dashboard and `make down` also removes its container. Manage Minecraft containers through the dashboard or the `mcrun` CLI.

## Web UI (development)

A starter React + Vite frontend lives in `ui/`. It proxies API requests to the Go server and provides forms to create, stop, or delete servers.

```bash
cd ui
npm install   # installs dependencies
npm run dev   # starts Vite on http://localhost:5173
```

Make sure the API (`./mcrun api --host 127.0.0.1 --port 8080`) is running so the UI can reach it via the dev server proxy (`/api` → `127.0.0.1:8080`).

Start the API and Vite together from the repo root with a JDK, Go, and Node.js available:

```bash
./gradlew dev
```

Open `http://localhost:5173`. The task installs the UI dependencies if needed. Press `Ctrl+C` to stop the API and Vite. Minecraft containers can be managed separately from the dashboard or CLI.

Vite listens on loopback by default. For development over a LAN or through a reverse proxy, set `MCRUN_DEV_HOST` to the interface address to listen on and `MCRUN_DEV_HMR_HOST` to the hostname the browser uses for hot reload, if needed. Export these variables in your shell or add them to `.local/.env.development` at the repository root.

### Building from Source

#### Prerequisites

Building the CLI from source, you will need the following installed:

- [Golang](https://golang.org/doc/install)
- [Docker](https://docs.docker.com/get-docker/)
- A supported JDK, such as Java 21 or 25, for the bundled Gradle wrapper

1. Clone the repository:

   ```bash
   git clone https://github.com/dm0275/mcrun.git 
   ```

2. Build the CLI using Gradle:

   ```bash
   ./gradlew build
   ```

3. The built CLI will be available in the `build` directory:

   ```bash
   ./build/mcrun-<os>-<arch>
   ```
