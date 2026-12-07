# How mcrun uses Docker

`mcrun` runs the Go API and serves the built React dashboard from one container. It uses **Docker socket sharing** to manage Minecraft servers. The same Docker daemon runs the dashboard and each Minecraft container. Docker-in-Docker would start a separate daemon inside the dashboard container.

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

Starting an existing Minecraft server reuses its Compose file. Run `make down` from the repository root to stop and remove the dashboard container. Use the dashboard’s **Stop** action or the `mcrun` CLI to stop a Minecraft server.

## Why the data path must match

The dashboard reads and writes data under `MCRUN_DIR`, which defaults to `~/.mcrun` on the host. The generated [Minecraft Compose file](../pkg/minecraft/minecraft.go) uses absolute paths from that directory for the world, mods, and configuration mounts.

Docker resolves those paths on the daemon side. The dashboard Compose file therefore mounts the data directory at the same absolute path inside the dashboard container. When the daemon runs in a VM, the bind source must be available to the daemon inside that VM. [Docker bind mounts](https://docs.docker.com/engine/storage/bind-mounts/#considerations-and-constraints)

## Dashboard and RCON access

The base Compose configuration publishes the web port on `127.0.0.1`. The published-image deployment binds to the Docker host address supplied in `MCRUN_BIND_IP`. Both use `MCRUN_WEB_PORT` to set the port. [Deployment instructions](../README.md#deploy-a-published-image)

Treat dashboard access as Docker administration because the API can control the daemon through its socket. [Docker daemon security](https://docs.docker.com/engine/security/#docker-daemon-attack-surface)

When RCON is enabled, the dashboard connects to the server’s published RCON port through `host.docker.internal`. Set `MCRUN_RCON_HOST` to use a different address. [Docker Compose networking](https://docs.docker.com/compose/how-tos/networking/#custom-dns-with-extra_hosts)
