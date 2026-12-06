# Minecraft LAN discovery

**Design proposal.** Minecraft Java 1.20.1 can find games automatically on the local network. In this design, the mcrun dashboard controls which servers are advertised, and a small process on the Mac sends the announcements. The announcer could ship in the same `mcrun` binary as an `advertise-lan` subcommand. Docker would still run the dashboard and the Minecraft servers. [Minecraft multiplayer guide](https://www.minecraft.net/en-us/article/how-play-minecraft-server) · [How mcrun uses Docker](../docs/docker-architecture.md)

## Where each part runs

```mermaid
flowchart LR
    admin["mcrun dashboard in a browser"]
    player["Minecraft Java client on the LAN"]

    subgraph mac["Mac running Docker Desktop"]
        subgraph docker["Docker containers"]
            api["mcrun backend"]
            world["WorldWar · internal TCP 25565"]
        end
        announce["Native macOS announcer"]
        game["Published game port · TCP 25566"]
    end

    admin -->|"Save Show in LAN Games"| api
    announce -->|"Read announcement list over localhost"| api
    announce -->|"Check Minecraft status"| game
    announce -->|"Send UDP multicast"| player
    player -->|"Join over TCP"| game
    game -->|"Docker forwards the connection"| world
```

Once the host announcer is set up, **Show in LAN Games** would be checked by default in **Create Server** and **Edit Server**. Existing servers would inherit that default. The backend would save the setting and supply the announcer with eligible server names and published game ports. The Docker deployment already publishes the dashboard API on `127.0.0.1:8080` by default and maps each world’s host game port to container port `25565`. [Dashboard Compose configuration](../compose.yaml) · [Minecraft Compose generator](../pkg/minecraft/minecraft.go)

## From an announcement to a join

The announcer would wait until WorldWar answers a Minecraft status ping, then send one UDP packet about every 1.5 seconds to the multicast group `224.0.2.60` on port `4445`. Java clients listening on the LAN read the display name from `[MOTD]` and the game port from `[AD]`. [Minecraft 1.20.1 LAN pinger](https://maven.fabricmc.net/docs/yarn-1.20.1%2Bbuild.10/net/minecraft/client/network/LanServerPinger.html) · [Packet format and interval](https://github.com/meh-is/LANAnnouncer/blob/master/README.md#technical-details)

```text
[MOTD]WorldWar[/MOTD][AD]25566[/AD]
```

```mermaid
sequenceDiagram
    participant A as Mac announcer (192.168.1.20)
    participant C as Minecraft Java client
    participant W as WorldWar (published game port)

    A->>W: Minecraft status ping on TCP 25566
    W-->>A: Status response
    A-->>C: UDP multicast to 224.0.2.60:4445 with name and game port
    Note over A: Repeats while WorldWar is enabled and responding
    Note over C: WorldWar appears in LAN Games
    C->>W: Player clicks Join and connects to 192.168.1.20:25566
```

The client takes the IP from the UDP packet’s **source address**. In this example, a packet from `192.168.1.20` advertising `25566` sends players to `192.168.1.20:25566`. Turning the checkbox off stops further announcements. Players who already had Multiplayer open can reopen it for a fresh scan. [Minecraft 1.20.1 LAN server list](https://mcstreetguy.github.io/ForgeJavaDocs/1.20.1-latest/net/minecraft/client/server/LanServerDetection.LanServerList.html)

## Where Nginx fits

If Nginx serves the dashboard over HTTP, the announcer belongs on the Mac that publishes the game ports. If a separate Nginx host accepts Minecraft TCP connections, run the announcer there and advertise the proxy’s game ports. In either case, LAN clients must be able to receive multicast from the announcer and reach its advertised TCP port. [Nginx TCP proxy documentation](https://nginx.org/en/docs/stream/ngx_stream_proxy_module.html)
