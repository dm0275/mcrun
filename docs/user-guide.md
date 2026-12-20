# Dashboard user guide

[Install MC Run](../README.md#deploy-a-published-image) · [Docker settings](docker-architecture.md) · [CLI and API](backend/README.md)

Open [the local dashboard](http://127.0.0.1:8080) or use the address your administrator configured. Sign in with a [local account](authentication.md). Select a world in **Servers** to see its controls. **Refresh** reloads the list. Your role and assignments determine which worlds and controls appear. Creators and administrators can [share a world from the Access tab](authentication.md#roles-and-world-access).

## Create a world

1. Select **New server**. For a modpack, start with [Import a Prism Launcher instance](#import-a-prism-launcher-instance).
2. Enter a unique **World name** such as `pine-valley`. Start with a letter or digit. Use letters, numbers, dots, underscores or hyphens. The name `cache` is reserved.
3. Choose **Vanilla** for an unmodded server, or **Forge** or **Fabric** for mods. Leave **Version** blank to use the server type's default.
4. Leave **Game port** on **Auto** unless you need a specific port. MC Run reserves assigned ports even when a world is stopped.
5. Leave **Enable RCON** off unless you need console commands. Leave the password blank to generate a unique password on first enable or keep the existing custom password when editing. See [upgrading RCON worlds](docker-architecture.md#upgrade-rcon-worlds).
6. Select **Create server**. The first start may take longer while Docker downloads the image. Open **Logs** to check startup progress.

## Join a game

In **Overview**, choose **Copy** under **Connect to this server**. In Minecraft Java Edition, open **Multiplayer → Add Server** and paste the address. Choose **Direct Connection** to join without saving it.

If the copied address starts with `localhost` or `127.0.0.1`, it works only on the Docker host. For other players, use the host's reachable address with the displayed game port. An administrator can [change the address shown in the dashboard](docker-architecture.md#network-settings).

With [LAN discovery](docker-architecture.md#lan-discovery-on-linux) enabled, toggle **Settings → Show in LAN Games** to show or hide the world while it runs.

## Share a Prism player pack

For a Forge 1.20.1 server, open **Overview** or **Mods**. This works with existing servers even if they were created without a Prism import.

1. Check the game address in **Overview**. Set `MCRUN_GAME_HOST` to a hostname players can reach if you use a proxy or manage the server from localhost.
2. Optionally, open **Choose pack mods**. Uncheck any JARs players should skip, then select **Save pack settings**. This affects future downloads only. The server keeps running with its own mods.
3. Select **Download Prism pack**. Share the ZIP directly or assign players to this world so they can download it themselves.
4. In Prism Launcher, choose **Add Instance → Import**, select the ZIP and launch the instance. In Minecraft, open **Multiplayer** and select the saved server. LAN discovery can stay off.

MC Run checks the server container for its Forge build when the server starts and when you download a pack. **Overview** shows the last detected build. If the container is gone, MC Run uses the last detected build or, for a server with no saved build, checks the local Docker image. If detection fails, check Docker, start the server and try the download again.

Each download includes the server address, Minecraft 1.20.1, the detected Forge build and selected active JARs, including manually installed files. MC Run reads regular JAR files directly under `mods/` and skips symbolic links and hard links. It leaves out saves, server configuration, credentials and disabled mods. After changing Forge or server mods, review the list again and share a fresh ZIP. Existing player instances do not update automatically.

**Exclude suggested mods** unchecks mods that may be unnecessary on the client. MC Run defaults newly installed Modrinth projects marked as unsupported on clients to unchecked. A Forge compatibility hint alone leaves the mod checked for review. Detection is incomplete. Check dependencies, any required client files and redistribution permissions before sharing.

## Manage a world

| To… | Choose |
| --- | --- |
| Shut down and keep the world | **Stop server** |
| Start a saved world | **Start server** |
| Restart a running world | **More → Restart server** |
| Change memory or RCON settings | **Edit server config → Server settings → Save changes** |
| Check the current mounts | **Folders** |

**Deleting a server permanently removes its world directory and configuration.** Back up anything you want to keep before choosing **More → Delete server → Delete forever**.

## Manage mods

Choose **Add mods** in **New server** or open an existing Forge or Fabric world's **Mods** tab. Only install trusted JARs. They execute code on the server.

- **Modrinth** — Search by name or paste a project URL. Choose **Versions** to see files for the selected loader and Minecraft version. MC Run preselects the newest compatible release. You can choose a prerelease. MC Run pins the selected version and checks the downloaded JAR against its published SHA-512 digest.
- **Upload files** — Drop local `.jar` files or choose **Browse files**. MC Run checks the archive and rejects obvious loader mismatches. Verify game version and server compatibility yourself.
- **CurseForge** — Search, direct downloads and manifest imports are unavailable. You can still manage installed JARs or upload trusted files.

Choose **Add** to review your selection, then **Create server** or **Save changes** to install it. Local files stay in the browser until you submit. Add required dependencies separately. On a running server, choose **Restart now** or **Later**. Changes take effect at the next start.

Use **Disable** to keep a managed JAR outside the active `mods/` folder and **Enable** to restore it. You can also remove managed JARs entirely. Files copied directly into `mods/` remain unmanaged. If a load fails, check **Logs** for missing dependencies or incompatible versions.

## Import a Prism Launcher instance

1. In **New server**, select **Import Prism Launcher ZIP**. Choose a native Prism export that includes `mods/`. To continue a single-player world, also include its folder under `saves/`.
2. If the export contains saves, open **Starting world** and choose **Import saved world — <folder name>** or leave **Generate a new world** selected. MC Run lists folders with a nonempty `saves/<folder>/level.dat` under `minecraft/` or `.minecraft/`.
3. Review the bundled JARs and deselect client-only mods. Keep the mods your save needs.
4. Under **Folders to mount**, review the directories directly under `minecraft/` or `.minecraft/`. The preview selects `config/`, `defaultconfigs/` and `kubejs/` when present. Each selected folder is copied and mounted at its original path.
5. Enter a unique **World name** for the server and select **Create server**. MC Run copies only the selected save into the server's `world/` directory before startup. The save keeps its seed.

Prism imports use **Minecraft 1.20.1 with Forge**. The preview compares the instance’s requested Forge build with the local Docker image and warns if they differ. If the image is unavailable, you can still import the ZIP. MC Run checks the container after startup. To change bundled mods later, use **Disable** or **Enable** in **Mods**, save and restart.

## Add a server folder

Open **Edit server config → Folders**, enter a path relative to the server folder and choose **Add folder**. Attach a ZIP to populate a new folder, or leave the ZIP field blank to mount an existing folder or create an empty one. Restart the server to apply the mount.

### Upload limits

- Each mod JAR defaults to a 128 MiB limit. One request can include up to 100 files and 512 MiB including form data.
- Prism and folder ZIPs default to a 2 GiB upload limit. Archives also have a 2 GiB expanded-size limit and a 20,000-entry limit. Unused Prism uploads expire after 30 minutes.

Administrators can [adjust upload limits](docker-architecture.md#upload-settings).

## Read logs and send commands

**Logs** shows the last 200 lines even when RCON is disabled. Choose 50 to 1,000 lines, refresh manually or copy the output. Active servers refresh every five seconds while the tab is visible. Scroll up to pause and choose **Jump to latest** to resume.

Copy any startup errors before stopping or restarting the world. MC Run removes the container when it stops a server. Check logs for player chat and IP addresses before sharing them.

To send a command, enable RCON in **Edit server config → Server settings**, save and restart. MC Run generates a password if needed. Open **Console**, enter a command such as `list` and choose **Send command**. Restrict access to the RCON port to trusted administrators.
