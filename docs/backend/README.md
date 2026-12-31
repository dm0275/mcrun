# MC Run backend

[Project overview](../../README.md) · [CLI](#use-the-cli) · [HTTP API](#http-api) · [Tests](#test-the-backend) · [Frontend](../../ui/README.md)

One Go binary provides the CLI and HTTP API. Both use the same world inventory and Docker daemon. Run the examples from the repository root on macOS or Linux.

| Directory | Responsibility |
| --- | --- |
| [cmd/](../../cmd/) | CLI commands and flags |
| [pkg/api/](../../pkg/api/) | HTTP handlers, sessions, dashboard hosting and uploads |
| [pkg/auth/](../../pkg/auth/) | Local credentials, account identities and role policy |
| [pkg/minecraft/](../../pkg/minecraft/) | World inventory, Compose files, ports and server lifecycle |
| [pkg/mods/](../../pkg/mods/) | Mod metadata and providers |

## Get the binary

Download the [release](https://github.com/dm0275/mcrun/releases) for your OS and architecture, save it as `mcrun` and run `chmod +x ./mcrun`. Alternatively, use the Go toolchain in [go.mod](../../go.mod) to build for your machine.

```bash
go build -mod=readonly -o ./mcrun .
./mcrun --help
```

For the full build, install a JDK such as Java 21 or 25 and run `./gradlew build`. The [Gradle configuration](../../build.gradle.kts) targets Linux and macOS on amd64 and arm64. Binaries appear under `build/mcrun-<os>-<arch>`.

## Use the CLI

Start Docker with the Compose plugin. This example starts a Forge server, lists the saved worlds and stops the example server.

```bash
./mcrun forge start --version forge-1.20.1 --world-name my-forge-world
./mcrun servers list
./mcrun forge stop --world-name my-forge-world
```

The list includes runtime state, type, version, mod count, Compose status and path when available. Run `./mcrun forge start --help` for loader-specific options.

## Run the API

Bind the standalone service to loopback. [Create an administrator](../authentication.md) before the first sign-in. The setup command also resets existing passwords.

```bash
./mcrun admin set admin  # only for setup or password reset
./mcrun api --host 127.0.0.1 --port 8080
```

To serve the [built frontend](../../ui/README.md#build-and-test) from the same process, add `--ui-dir ui/dist`. For live UI development, use [the combined dev task](../../ui/README.md#run-the-dashboard-and-api-together).

## HTTP API

Set `API` in a second terminal. Use the first URL for the standalone service. For the dashboard, use the second URL with your configured host and web port.

```bash
API=http://localhost:8080
# API=http://localhost:8080/api
curl "$API/healthz"
```

A healthy API returns `{"status":"ok"}`. Sign in once and use the cookie jar for the following examples. This command prompts for the password without putting it in shell history. Use localhost or HTTPS for secure cookies.

```bash
cookies=$(mktemp)
trap 'rm -f "$cookies"' EXIT
python3 -c 'import getpass,json; print(json.dumps(dict(username="admin",password=getpass.getpass())))' |
  curl -fsS -c "$cookies" --json @- "$API/auth/login"
curl -fsS -b "$cookies" "$API/auth/session"
```

Sign out with `curl -b "$cookies" -X POST "$API/auth/logout"`. Missing, revoked and expired sessions return HTTP 401 on management routes. A signed-in user missing a required permission receives 403. Quota violations return 422. See [roles and limits](../authentication.md#configure-capabilities-and-quotas). Sign-in throttling returns 429. RCON passwords are write-only in the API. Omit `rconPassword` to generate a password when enabling RCON or keep an existing custom password when updating. [Upgrade older RCON worlds](../docker-architecture.md#upgrade-rcon-worlds) before starting them.

The [router](../../pkg/api/server.go) uses the following paths relative to `API`. Replace `{world}` with the world name.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Check liveness |
| POST | `/auth/login` | Send JSON with `username` and `password` and receive a session cookie |
| GET | `/auth/session` | Read the issuer, subject, username, role, capabilities and quotas |
| POST | `/auth/logout` | Revoke the current session and clear its cookie |
| GET | `/account` | Read your own profile, visible owned and assigned worlds, permissions, limits and usage. Unknown usage values are null. |
| POST | `/account/password` | Local users send JSON with `currentPassword` and `newPassword`. Success returns 204 and revokes all sessions. Incorrect current passwords return 403, policy violations 422 and throttled checks 429. |
| GET | `/accounts` | Admins list local usernames, roles, issuers and optional `pending`, `suspended` and `linkExpires` fields. Expiry is in Unix seconds. |
| POST | `/account-links` | Local admins send `currentPassword`, `username` and `action`. Use `invite` with a non-admin `role` and optional `worlds` array, `reissue` for pending users, `reset` for active users or `revoke`. For `reissue`, `reset` and `revoke`, send the profile’s quoted `ETag` in `If-Match`. Missing tags return 428 and stale edits return 412. Reopen the profile before retrying. Issuance returns `token` and `expires` once. Revocation returns 204. |
| POST | `/auth/link/inspect` | Send a valid `token` in JSON to see the account, role, pending status, expiry and password minimum. No session required. |
| POST | `/auth/link/redeem` | Send `token` and `password` in JSON. Success consumes the link and returns 204 without signing in. Invalid or expired links return 400. Invalid passwords return 422. |
| GET | `/accounts/{username}` | Admins inspect a local profile. Non-admin accounts include an `ETag` response header for edits. |
| PATCH | `/accounts/{username}` | Local admins send the quoted account tag in `If-Match` and JSON with `currentPassword` and `action`. Use `role` with a `role` value of `player`, `operator` or `creator`, or use `suspend` or `reactivate` without a role. Success returns 204 and revokes sessions and reset links. Missing tags return 428, stale edits 412 and a short password blocking promotion 422. |
| GET | `/accounts/{username}/access` | Local admins review a non-admin account’s visible owned, assigned, available and administrator-controlled servers, eligible recipients and hidden counts. Compare `accountTag` with the profile tag. Use this response’s separate `ETag` for access changes and deletion. |
| PATCH | `/accounts/{username}/access` | Send the access tag in `If-Match` and JSON with `currentPassword`, `world` and `action`. Use `assign`, `revoke`, `adopt` (take ownership from administrator control) or `transfer`. For transfer, specify `disposition` of `admin` or `transfer` with a `recipient` username. |
| DELETE | `/accounts/{username}` | Send the access tag in `If-Match` and JSON with `currentPassword`, `confirmation` matching the username and `disposition` as above. Applies to all owned servers, including hidden ones. Clears assignments and removes the account. Both writes return 204 on success, 428 for missing tags, 412 for stale edits, 409 for an ineligible change or unreliable inventory and 422 for failed quota checks. |
| GET | `/capabilities` | Read LAN discovery support and game host |
| GET | `/servers` | List visible worlds with effective capabilities for each |
| POST | `/servers` | Provision and start a world |
| PATCH | `/servers/{world}` | Update memory, RCON or mods |
| GET, POST, DELETE | `/servers/{world}/access` | List the owner and members, grant or revoke an assignment. Send `{"username":"lee"}` for writes. |
| POST | `/servers/{world}/stop` | Stop a world and retain its files |
| POST | `/servers/{world}/start` | Start from saved Compose configuration |
| DELETE | `/servers/{world}` | Permanently remove a world and its configuration |
| GET | `/servers/{world}/logs` | Read container output |
| POST | `/servers/{world}/rcon` | Send a command such as `{"command":"list"}` |
| POST | `/servers/{world}/mounts?path=resourcepacks` | Mount a folder with an empty body or an `application/zip` archive |
| PATCH | `/servers/{world}/lan-discovery` | Set `{"showInLanGames":true}` |
| GET | `/servers/{world}/prism-pack` | Download the current Forge 1.20.1 player ZIP |
| GET | `/servers/{world}/prism-pack/mods` | Read active JARs, inclusion choices, compatibility hints and `updatedAt` |
| PATCH | `/servers/{world}/prism-pack/mods` | Save player pack exclusions without changing active mods |
| GET | `/lan-worlds` | Read the LAN announcer inventory |
| GET | `/mods/modrinth/search` | Search projects |
| GET | `/mods/modrinth/versions` | Find compatible files |
| POST | `/imports/prism` | Stage an `application/zip` archive for preview |
| DELETE | `/imports/prism/{id}` | Discard a staged import |

### Create a server

Only `worldName` is required. `type` defaults to `vanilla`. Use `forge` or `fabric` for modded servers. Set `version` to a published tag from `dm0275/minecraft-server`. Use a new name for this example.

For new worlds, omit `port` or `rconPort` or pass `"auto"` to choose the first available TCP port starting at `25565` for gameplay and `25575` for RCON. Auto skips saved assignments and TCP ports published by running Docker containers. RCON gets a port when enabled. Pass a numeric port string to choose a specific port. The dashboard defaults to **Auto** for both fields, and ports assigned to worlds stay reserved when they stop.

```bash
curl -b "$cookies" -X POST "$API/servers" \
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

A successful request returns HTTP 201.

```json
{
  "status": "starting",
  "type": "forge",
  "worldName": "my-forge-world"
}
```

Invalid input, including an already reserved port, returns `400`. A port conflict during Docker startup returns `409`. Server preparation or startup failures can return `500`.

### List worlds

The inventory includes provisioned servers under `MCRUN_DIR` (defaults to `~/.mcrun`). A server is listed when its directory has server metadata or a corresponding saved Compose file. Add exact directory names to `$MCRUN_DIR/.mcrunignore`, one per line, to hide them from the dashboard and `mcrun servers list`. Blank lines and lines starting with `#` are skipped. Hidden servers keep their assigned ports.

```bash
curl -b "$cookies" "$API/servers"
```

Example response with selected fields for a modded world.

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

### Read logs

The API returns the current Minecraft container's output as plain text. The optional `tail` parameter accepts integers from 1 to 1,000 and defaults to 200. If the output exceeds 512 KiB, the response keeps the newest bytes and includes `X-Logs-Truncated: true`.

```bash
curl -b "$cookies" "$API/servers/my-forge-world/logs?tail=200"
```

An exited container can still show startup errors. Stopping a server through mcrun removes its container, and mcrun keeps no log history across stops or restarts. The API returns `204` when the world has no matching container, `404` for unknown or hidden worlds, `400` for invalid line counts, and `503` if Docker cannot read the logs.

### Stop and start a saved world

```bash
curl -b "$cookies" -X POST "$API/servers/my-forge-world/stop"
curl -b "$cookies" -X POST "$API/servers/my-forge-world/start"
```

Both return `202` with `worldName` and a `status` of `stopping` or `starting`. A missing Compose file returns `404`. Check the logs for game readiness after starting.

### Update a world

Send only the settings you want to change. Use the latest `metadata.updatedAt` as `expectedUpdatedAt` to detect concurrent edits. If the API returns `409` for a stale update, reload the inventory and review the changes before retrying.

```bash
curl -b "$cookies" -X PATCH "$API/servers/my-forge-world" \
  -H 'Content-Type: application/json' \
  -d '{"maxMemory":"6G"}'
```

Restart the world to apply saved settings.

### Mods and Prism imports

- `GET /mods/modrinth/search?q=example&loader=forge&gameVersion=1.20.1` returns matching projects.
- `GET /mods/modrinth/versions?projectId=example&loader=forge&gameVersion=1.20.1` lists compatible versions. Use the project and version IDs in `mods` as shown in the server response above.
- `POST /servers` and `PATCH /servers/{world}` accept JSON or a multipart form with a JSON `config` field and repeated `files` fields for local JARs. Browser uploads send `X-Mcrun-Upload: 1`.
- On PATCH, omit `mods` to keep the managed selection and append uploads. If supplied, `mods` is the full desired managed list before new uploads. Bundled Prism toggles use `disabledPrismMods` separately.
- For Prism, send a ZIP to `POST /imports/prism`. Use the preview ID as `prismImportId` in `POST /servers` with the selected `prismMods` and `prismMountDirs`. See [supported versions and limits](../user-guide.md#import-a-prism-launcher-instance).
- To start from a save, set `prismWorld` to one exact folder name from the preview's `worlds` array. The server copies that save into `world/` and ignores `seed`. Omit `prismWorld` or pass an empty string to generate a fresh world. The required `worldName` independently names the new server.

### Prism player packs

Download a [player pack](../user-guide.md#share-a-prism-player-pack) for a server with a published game port. The saved multiplayer address uses `MCRUN_GAME_HOST` or the HTTP request hostname and the published TCP port mapped to 25565. If a proxy rewrites the Host header, configure `MCRUN_GAME_HOST` explicitly.

```bash
curl -b "$cookies" -f "$API/servers/my-forge-world/prism-pack" -o my-forge-world-prism.zip
```

The upload preview includes `imageForgeVersion` when the local image can be inspected. Server metadata keeps the imported `prismForgeVersion` separate from `loaderVersion`, the last Forge build detected in the server container. Detection leaves the settings revision unchanged. Downloads prefer the container, then the saved build, then the local image if the container and saved build are unavailable. An incompatible container or an unresolved build returns HTTP 422. MC Run never substitutes the requested client build.

Read `prism-pack/mods` and send its `updatedAt` as `expectedUpdatedAt` with the complete `excludedMods` array of active filenames. An empty array includes all active JARs. An outdated revision returns 409. The settings persist by filename across downloads and server restarts.

The editor flags Modrinth `client_side=unsupported` as `serverOnly` when recorded at installation. It sets `clientOptional` if every mod in a JAR declares [Forge's IGNORE_SERVER_VERSION display test](https://docs.minecraftforge.net/en/1.20.1/concepts/sides/#writing-one-sided-mods). This is a compatibility hint. No JARs are executed to classify them.

The API stages up to two temporary archives at once and removes each after transfer. Each ZIP is limited to 20,000 entries and 2 GiB of expanded data. Allow space in the API container's temporary directory.

### Delete a world

**This permanently removes the entire world directory and generated Compose file.** Back up any data you need first. The API attempts to stop the server before removal.

```bash
curl -b "$cookies" -X DELETE "$API/servers/my-forge-world"
```

Success returns `202` with `{"status":"deleted","worldName":"my-forge-world"}`. A missing directory returns `404`. A failed stop or deletion returns `500`.

## Storage and permissions

Set `MCRUN_DIR` to the same absolute host path for the CLI and API. See [Docker mounts](../docker-architecture.md#why-the-data-path-must-match). Entries in `mountDirs` are relative to the server directory. All bind sources must resolve under `MCRUN_DIR` when creating or starting a saved server.

Keep `MCRUN_DIR`, each server's top-level directory, Compose files, metadata and temporary staging directories writable only by trusted host administrators and mcrun. Give game containers write access only to their configured bind sources. The provisioning lock coordinates the dashboard and CLI. It cannot prevent other processes from changing files inside mounts. Pause external writers during updates and restores, particularly for shared folders or managed JARs.

Keep Compose files and `metadata.json` as regular files. Updates reject symbolic links and restrict new and rewritten files to owner read/write permissions or stricter. Shared bind sources can still use links that resolve under `MCRUN_DIR`.

The configured Go toolchain uses [directory-relative filesystem operations](https://pkg.go.dev/os#Root) for Compose and metadata updates, directory creation, ZIP extraction, mount publication and managed JAR moves. The authentication dependencies require Go 1.26 or newer. A failed mod rollback can leave a `.managed-mods-*` recovery directory in the server directory. Check the reported path and compare its files with the active and disabled mods before cleaning it up.

## Test the backend

Run `go test -mod=readonly ./...` for the standard suite. To reproduce the Go CI checks, use a race-enabled Go toolchain with a C compiler.

```bash
go vet -mod=readonly -tags=integration ./...
mkdir -p build
go test -mod=readonly -race -count=1 -coverpkg=./... -coverprofile=build/go-coverage.out ./...
go tool cover -func=build/go-coverage.out
```

On pull requests and pushes to `main`, [All checks passed](../../.github/workflows/main.yml) requires the Gradle build, Go validation, [frontend tests](../../ui/README.md#build-and-test) and security job. CI reports Go statement coverage without a minimum threshold. The frontend job runs the browser integration test against the Go handler.

## Merge requirements for main

The [Protect main ruleset](https://github.com/dm0275/mcrun/rules/29634632) requires an up-to-date branch, resolved review conversations and **All checks passed**. GitHub separately requires [CodeQL results](../../.github/workflows/codeql.yml). Pending scans and new medium, high or critical security alerts block merging, including auto-merge. Docker release jobs run after a version bump reaches `main`.

GitHub enforces the live ruleset. The [checked-in snapshot](../../.github/rulesets/protect-main.json) records its configuration for review. Editing the file alone does not update GitHub. After a ruleset change, compare the live settings with the snapshot from the repository root. A match prints `true`.

```bash
gh api repos/dm0275/mcrun/rulesets/29634632 |
  jq -e --slurpfile expected .github/rulesets/protect-main.json \
    '{name,target,enforcement,bypass_actors,conditions,rules} == $expected[0]'
```
