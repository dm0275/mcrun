# MC Run

MC Run manages **Vanilla, Forge and Fabric** Minecraft Java servers in Docker. Use the web dashboard to create worlds, import Prism Launcher packs, manage mods and read logs. The [CLI and HTTP API](docs/backend/README.md) let you manage the same worlds from a terminal or script.

[Quick start](#local-admin-sign-in) · [Dashboard guide](docs/user-guide.md) · [Developer and deployment guides](#guides)

![MC Run dashboard showing three sample worlds and the connection address for a Forge server](docs/images/dashboard.png)

## Local admin sign-in

The dashboard and API require local sign-in. From the repository root on the Docker host, build the dashboard and create your account.

```bash
make rebuild
docker compose exec mcrun mcrun admin set admin
```

Sign in at [the local dashboard](http://127.0.0.1:8080). For remote access, use HTTPS. Give creators, operators and players their own accounts. See [roles, quotas and account setup](docs/authentication.md).

## Deploy a published image

> [!WARNING]
> The older example image below and releases through v0.11.1 do not include local authentication. Use the source build above for admin sign-in.

Install Git, Make and [Docker](https://docs.docker.com/get-docker/) with Compose 2.24.4 or newer. Run these commands on the Docker host. The clone provides the Makefile and Compose files. `make deploy` pulls the [published dashboard image](https://hub.docker.com/r/dm0275/mcrun/tags) without compiling the application.

> [!IMPORTANT]
> The dashboard controls Docker through the host socket. Give access only to trusted administrators. The example keeps the dashboard and API on the local machine.

```bash
git clone https://github.com/dm0275/mcrun.git
cd mcrun
make deploy TAG=v0.9.1 MCRUN_BIND_IP=127.0.0.1
make status
```

1. Open [the dashboard](http://127.0.0.1:8080) and choose **New server**.
2. Enter a world name such as `pine-valley` and choose a server type.
3. Uncheck **Enable RCON** unless you need the remote console. If you keep it enabled, change the default password and restrict access to the RCON port. Select **Create server**.
4. Once the server is ready, copy its game address from **Overview**. In Minecraft Java Edition, choose **Multiplayer → Add Server**.

For players on another machine, [configure the game address](docs/docker-architecture.md#network-settings). Players only need the game port. Keep the management dashboard private.

## How it works

The dashboard and Go API [share one container](docs/docker-architecture.md#how-mc-run-uses-docker). The API asks Docker to run each world in a separate [Minecraft server container](https://github.com/dm0275/minecraft-server-docker). World data, mods and configuration live on the host under `~/.mcrun` by default.

Stopping the dashboard with `make stop` leaves Minecraft servers running. Use **Stop server** in the dashboard to shut down a world.

## Guides

| I want to… | Read |
| --- | --- |
| Import a Prism pack, install mods or troubleshoot a world | [Dashboard user guide](docs/user-guide.md) |
| Upgrade, build from source, set up a reverse proxy or enable LAN discovery | [Docker deployment and architecture](docs/docker-architecture.md) |
| Run the CLI, automate server management or develop the Go service | [Backend README](docs/backend/README.md) |
| Run the React dashboard locally or test it against the Go API | [Frontend README](ui/README.md) |
