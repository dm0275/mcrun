# Docker deployment and architecture

[Published image quick start](../README.md#deploy-a-published-image) · [Dashboard user guide](user-guide.md) · [Backend](backend/README.md)

Run Make commands from the repository root on the Docker host. Use `make` to list all targets.

## Deploy or update the dashboard

Start with the [published image quick start](../README.md#deploy-a-published-image). If migrating from `docker run`, stop the previous dashboard container first and reuse its data directory and web port.

To upgrade or roll back, rerun `make deploy` with the desired [version tag](https://hub.docker.com/r/dm0275/mcrun/tags) and the same bind address and data directory. Save `MCRUN_BIND_IP` in the repository's `.env` file to reuse it across deployments.

| Command | Effect |
| --- | --- |
| `make status` | Show the dashboard and LAN announcer containers |
| `make logs` | Follow their logs. For Minecraft logs, use [the dashboard](user-guide.md#read-logs-and-send-commands). |
| `make restart` | Restart the dashboard with its current settings |
| `make stop` | Stop the dashboard and announcer |
| `make down` | Stop and remove those containers |

Minecraft containers run independently. Use **Stop server** in the dashboard or the [CLI](backend/README.md#use-the-cli) to stop a world.

## Build from source

Run `make rebuild` to build the dashboard image from the checkout and recreate the service on loopback. Use `make build` to build only or `make up` to start the source configuration. For a published image, keep using `make deploy` when you change settings.

After the first build, [create an administrator](authentication.md#first-sign-in-and-upgrades) with `docker compose exec mcrun mcrun admin set admin`.

Local source builds report `Version: dev` by default. To test a versioned image, use a JDK such as Java 21 and run the following from the repository root.

```bash
./gradlew writeVersion
docker build --build-arg VERSION="$(cat build/version.txt)" -t mcrun:local .
docker run --rm mcrun:local version
```

The full Gradle build also writes `build/version.txt`. Docker checks the compiled CLI version on each target platform. Cross-platform builds need a builder that can run both architectures.

## Network settings

The dashboard can control the host Docker daemon. Grant the [least access needed](authentication.md#roles-and-world-access) to dashboard and API users. Restrict direct RCON access to trusted administrators. Players connect to the published game port. [Docker daemon security](https://docs.docker.com/engine/security/#docker-daemon-attack-surface)

Set these variables in the shell or the repository's `.env` file, then rerun `make deploy` or `make rebuild` as appropriate.

| Setting | Purpose |
| --- | --- |
| `MCRUN_BIND_IP` | Required for published images. Use `127.0.0.1` for local access or a specific address assigned to the Docker host for a trusted network. Source builds bind to loopback. |
| `MCRUN_WEB_PORT` | Host port for the dashboard and API, default `8080`. Use HTTP on loopback or HTTPS through a reverse proxy. |
| `MCRUN_GAME_HOST` | Hostname or IP shown to players and saved in [Prism player packs](user-guide.md#share-a-prism-player-pack) alongside the published game port. Defaults to the dashboard hostname. Set it explicitly when a proxy rewrites the Host header. |
| `MCRUN_RCON_HOST` | Compose defaults to `container` for a temporary connection to the world’s private Docker network. The standalone binary defaults to `127.0.0.1`. A hostname or IP explicitly selects a direct connection to the published port. |
| `MCRUN_RCON_BIND_IP` | Host IPv4 address for RCON. Defaults to `127.0.0.1`. Only set a different IP for intentional external access on a trusted network. |
| `MCRUN_DOCKER_SOCKET` | Host socket path, default `/var/run/docker.sock`. |

## Upgrade RCON worlds

Keep RCON disabled unless you use the console. Use Docker Engine 28 or newer for [loopback port isolation](https://docs.docker.com/engine/network/port-publishing/) and [network gateway priorities](https://docs.docker.com/engine/release-notes/28/). In Compose, leave the dashboard’s default container hostname intact. MC Run uses it to [join the world network](https://docs.docker.com/reference/cli/docker/network/connect/) only for the duration of a command. Standalone installations use the loopback port directly. For an explicit external binding, restrict the port to trusted hosts and set the standalone client’s destination to match.

1. Stop older RCON-enabled worlds before upgrading. Existing containers retain their old port bindings until recreated.
2. Deploy the updated dashboard with the matching Compose file. Remove any old `MCRUN_RCON_HOST=host.docker.internal` override to use the private connection.
3. For each affected world, open **Edit server config → Server settings** and save. A blank password preserves an existing custom password. Missing or legacy default passwords are replaced automatically. Supply a fresh unique password if you previously exposed it.
4. Start the world and verify **Console** access. The API refuses to start saved Compose files with an unsafe RCON binding or missing/default password. Repeat the save and restart after changing the bind address.

## Connect a reverse proxy on the same Docker host

Start the proxy stack first so its network exists. Pass the network name to Make each time you run `deploy`, `up`, or `rebuild`, or export it in your shell. Make selects [compose.proxy.yaml](../compose.proxy.yaml) before Compose reads `.env`, so setting the network name in `.env` alone has no effect.

```bash
make deploy TAG=v0.9.1 MCRUN_BIND_IP=127.0.0.1 MCRUN_PROXY_NETWORK=lan_proxy
```

Use `http://mcrun:8080` as the proxy upstream for both the dashboard and API. The example binds the host port to loopback. Terminate HTTPS at the proxy and preserve the original Host header. Keep port 8080 private. Remote browsers need HTTPS for the secure session cookie. The proxy always uses container port 8080, even when `MCRUN_WEB_PORT` changes.

Only the dashboard joins the proxy network. Use a trusted network because other containers on it can reach the management API. Game ports and LAN discovery settings stay unchanged. To return to standalone mode, unset `MCRUN_PROXY_NETWORK` and redeploy with the desired bind IP.

## LAN discovery on Linux

LAN discovery defaults to off on every OS. Managed discovery is available only on native Linux Docker Engine. To enable it, add this to the deployment's `.env` file before starting or redeploying the dashboard.

```dotenv
MCRUN_LAN_DISCOVERY=compose
```

Once enabled, **Show in LAN Games** is checked by default for each world. Start a world through mcrun and open **Multiplayer** from a Minecraft Java client on the same LAN. The world appears after its published game port answers a Minecraft status request. Change the setting under the world's **Settings** to show or hide the world while the game keeps running.

On a published-image deployment, the announcer uses `MCRUN_BIND_IP` by default. Set `MCRUN_LAN_IP` to choose a different IPv4 address on the Docker host. A source build uses the host's default IPv4 route unless `MCRUN_LAN_IP` is set. To turn discovery off for the deployment, remove `MCRUN_LAN_DISCOVERY` or set it to `off`, then rerun `make deploy` or `make rebuild`.

`make deploy`, `make up`, and `make rebuild` manage one host-networked `mcrun-lan-announcer` container alongside the dashboard. The dashboard rotates a token in the `lan-token` volume at startup. The announcer mounts it read-only and uses it only for `GET /lan-worlds`. It reads the dashboard's world inventory and staggers announcements across the ready ports. Each world stores its own discovery preference. On upgrade, the dashboard retires the old per-world announcers before serving the shared inventory. [Docker host networking](https://docs.docker.com/engine/network/drivers/host/)

If you bind the dashboard to loopback, set `MCRUN_LAN_IP` to the host's LAN IPv4 address for discovery.

## Upload settings

Set `MCRUN_MOD_MAX_UPLOAD_MIB` to adjust the per-JAR limit (1–512 MiB, default 128). Set `MCRUN_PRISM_MAX_UPLOAD_MIB` to adjust the Prism and folder ZIP limit (default 2048 MiB). [Request and archive limits](user-guide.md#upload-limits) still apply.

## How MC Run uses Docker

`mcrun` runs the Go API and serves the built React dashboard from one container. It uses **Docker socket sharing** to manage Minecraft servers. The same Docker daemon runs the dashboard and each Minecraft container.

```mermaid
flowchart LR
    browser["Browser"] --> dashboard["mcrun container"]
    dashboard -->|"Docker CLI through /var/run/docker.sock"| daemon["Docker daemon"]
    daemon --> minecraft["Minecraft container"]
```

## When you create a Minecraft server

1. The dashboard sends the request to the Go API. The API prepares the world and mods directories, then writes a `docker-compose-<world>.yaml` file under `MCRUN_DIR`.
2. The API runs `docker compose -f <compose-file> up -d` using the Docker CLI and Compose plugin included in the [dashboard image](../Dockerfile).
3. The CLI connects through `/var/run/docker.sock`, which the [dashboard Compose file](../compose.yaml) mounts into the container. The daemon creates the Minecraft container alongside the dashboard.

## Why the data path must match

The dashboard reads and writes data under `MCRUN_DIR`, which defaults to `~/.mcrun` on the host. The generated [Minecraft Compose file](../pkg/minecraft/minecraft.go) uses absolute paths from that directory for the world, mods, and configuration mounts.

Docker resolves those paths on the daemon side. The dashboard Compose file therefore mounts the data directory at the same absolute path inside the dashboard container. When the daemon runs in a VM, the bind source must be available to the daemon inside that VM. [Docker bind mounts](https://docs.docker.com/engine/storage/bind-mounts/#considerations-and-constraints)

Set `MCRUN_DIR` to an absolute host path to change the data directory. Review [storage and permissions](backend/README.md#storage-and-permissions) before sharing folders or restoring backups.

## Publish a dashboard image

A Docker release starts with a version increase in `build.gradle.kts`. After the bump reaches `main` and required checks pass, GitHub Actions builds and verifies a Linux amd64 and arm64 image. Review the source, changes and digest in the run summary before approving publication.

The approved job rechecks the saved image and release state, then verifies the version tag before pointing `latest` at the same digest. Pin the version tag to control when a deployment upgrades.

If publication fails partway through, rerun the failed job within the image artifact's seven-day retention period and review the deployment again. Reuse the same build. A different digest for an existing version stops publication.

For an authorized manual build, set `RELEASE_TAG` to the project version prefixed with `v`. The Make target runs `./gradlew writeVersion` and checks the tag against the generated file before pushing. Use a JDK and a Buildx builder that supports both platforms. GitHub Actions manages the `latest` release tag. Set `MCRUN_IMAGE` to push to a different repository. [Docker multi-platform builds](https://docs.docker.com/build/building/multi-platform/)

```bash
docker login
make docker-push TAG="$RELEASE_TAG"
```
