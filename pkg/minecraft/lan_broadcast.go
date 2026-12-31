package minecraft

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"syscall"
	"time"
)

const (
	lanDiscoveryPort     = 4445
	lanInventoryInterval = 3 * time.Second
	lanSendSpacing       = 750 * time.Millisecond
	lanWorldInterval     = 1500 * time.Millisecond
)

// AdvertiseLAN announces one Minecraft world while it answers status requests.
func AdvertiseLAN(ctx context.Context, world, bindIP string, port int) error {
	if err := ValidateWorldName(world); err != nil {
		return err
	}
	if port < 1 || port > maxTCPPort {
		return fmt.Errorf("invalid game port %d", port)
	}
	return announceLAN(ctx, bindIP, func(context.Context) ([]LANWorld, error) {
		return []LANWorld{{Name: world, Port: port}}, nil
	})
}

// AdvertiseLANInventory announces the current worlds from a dashboard's LAN inventory.
func AdvertiseLANInventory(ctx context.Context, inventoryURL, bindIP string) error {
	if !composeLANDiscoveryEnabled() {
		log.Print("Shared LAN discovery is off. Set MCRUN_LAN_DISCOVERY=compose to enable it.")
		// Stay idle if Compose started this service with its restart policy enabled.
		<-ctx.Done()
		return nil
	}
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return announceLAN(ctx, bindIP, func(ctx context.Context) ([]LANWorld, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, inventoryURL, nil)
		if err != nil {
			return nil, err
		}
		if path := os.Getenv("MCRUN_LAN_TOKEN_FILE"); path != "" {
			token, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			request.Header.Set("Authorization", "Bearer "+string(token))
		}
		response, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("LAN inventory returned HTTP %d", response.StatusCode)
		}
		var worlds []LANWorld
		if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&worlds); err != nil {
			return nil, fmt.Errorf("decode LAN inventory: %w", err)
		}
		return worlds, nil
	})
}

func announceLAN(ctx context.Context, bindIP string, inventory func(context.Context) ([]LANWorld, error)) error {
	source, broadcast, err := lanAddresses(bindIP)
	if err != nil {
		return err
	}
	config := net.ListenConfig{Control: func(_, _ string, connection syscall.RawConn) error {
		var socketErr error
		if err := connection.Control(func(fd uintptr) {
			socketErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
		}); err != nil {
			return err
		}
		return socketErr
	}}
	udp, err := config.ListenPacket(ctx, "udp4", net.JoinHostPort(source.String(), "0"))
	if err != nil {
		return fmt.Errorf("bind LAN announcer: %w", err)
	}
	defer udp.Close()
	destination := &net.UDPAddr{IP: broadcast, Port: lanDiscoveryPort}
	return runLANAnnouncements(ctx, source.String(), inventory, minecraftStatus, func(world LANWorld) error {
		packet := []byte(fmt.Sprintf("[MOTD]%s[/MOTD][AD]%d[/AD]", world.Name, world.Port))
		if err := udp.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			return err
		}
		if _, err := udp.WriteTo(packet, destination); err != nil {
			return fmt.Errorf("broadcast LAN announcement: %w", err)
		}
		return nil
	})
}

func runLANAnnouncements(ctx context.Context, source string, inventory func(context.Context) ([]LANWorld, error),
	ready func(context.Context, string, int) bool, send func(LANWorld) error) error {
	var worlds []LANWorld
	var inventoryFailed bool
	var lastPort int
	active := make(map[LANWorld]bool)
	poll := time.NewTimer(0)
	defer poll.Stop()
	broadcast := time.NewTimer(lanSendSpacing)
	defer broadcast.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
			fetched, err := inventory(ctx)
			if err != nil {
				if !inventoryFailed && ctx.Err() == nil {
					log.Printf("LAN inventory unavailable: %v", err)
				}
				fetched = nil
			}
			inventoryFailed = err != nil
			worlds = lanWorldsForAddress(fetched, source)
			for world := range active {
				i := sort.Search(len(worlds), func(i int) bool { return worlds[i].Port >= world.Port })
				if i == len(worlds) || worlds[i] != world {
					log.Printf("Stopped advertising %s on port %d", world.Name, world.Port)
					delete(active, world)
				}
			}
			poll.Reset(lanInventoryInterval)
		case <-broadcast.C:
			if len(worlds) == 0 {
				broadcast.Reset(lanSendSpacing)
				continue
			}
			index := sort.Search(len(worlds), func(i int) bool { return worlds[i].Port > lastPort })
			world := worlds[index%len(worlds)]
			lastPort = world.Port
			if ready(ctx, source, world.Port) && ctx.Err() == nil {
				if err := send(world); err != nil {
					return err
				}
				if !active[world] {
					log.Printf("Advertising %s on port %d", world.Name, world.Port)
					active[world] = true
				}
			} else if active[world] {
				log.Printf("Stopped advertising %s on port %d", world.Name, world.Port)
				delete(active, world)
			}
			broadcast.Reset(max(lanSendSpacing, lanWorldInterval/time.Duration(len(worlds))))
		}
	}
}

func lanWorldsForAddress(inventory []LANWorld, source string) []LANWorld {
	worlds := make([]LANWorld, 0, len(inventory))
	seen := make(map[int]bool)
	for _, world := range inventory {
		if world.HostIP != "" && world.HostIP != source || world.Port < 1 || world.Port > maxTCPPort ||
			seen[world.Port] || ValidateWorldName(world.Name) != nil {
			continue
		}
		seen[world.Port] = true
		world.HostIP = ""
		worlds = append(worlds, world)
	}
	sort.Slice(worlds, func(i, j int) bool { return worlds[i].Port < worlds[j].Port })
	return worlds
}

func lanAddresses(bindIP string) (net.IP, net.IP, error) {
	source := net.ParseIP(bindIP).To4()
	if bindIP == "" || source.IsUnspecified() {
		// A UDP connect selects a local route without sending a datagram.
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9})
		if err != nil {
			return nil, nil, fmt.Errorf("select LAN IPv4 address (set MCRUN_LAN_IP to override): %w", err)
		}
		source = conn.LocalAddr().(*net.UDPAddr).IP.To4()
		conn.Close()
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, nil, err
	}
	for _, iface := range interfaces {
		if iface.Flags&(net.FlagUp|net.FlagBroadcast) != net.FlagUp|net.FlagBroadcast || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if ok && source.Equal(network.IP) {
				if broadcast := ipv4Broadcast(network); broadcast != nil {
					return source, broadcast, nil
				}
			}
		}
	}
	return nil, nil, fmt.Errorf("LAN IPv4 address %q needs an active broadcast interface (set MCRUN_LAN_IP)", source)
}

func ipv4Broadcast(network *net.IPNet) net.IP {
	ones, bits := network.Mask.Size()
	ip := network.IP.To4()
	if ip == nil || bits != 32 || ones >= 31 {
		return nil
	}
	return net.IPv4(ip[0]|^network.Mask[0], ip[1]|^network.Mask[1], ip[2]|^network.Mask[2], ip[3]|^network.Mask[3]).To4()
}

func minecraftStatus(ctx context.Context, host string, port int) bool {
	probeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(probeCtx, "tcp4", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	defer conn.Close()
	deadline, _ := probeCtx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return false
	}

	// Status handshake with protocol -1, followed by the empty status request.
	handshake := binary.AppendUvarint([]byte{0}, uint64(^uint32(0)))
	handshake = binary.AppendUvarint(handshake, uint64(len(host)))
	handshake = append(handshake, host...)
	handshake = binary.BigEndian.AppendUint16(handshake, uint16(port))
	handshake = append(handshake, 1)
	request := append(binary.AppendUvarint(nil, uint64(len(handshake))), handshake...)
	if _, err := conn.Write(append(request, 1, 0)); err != nil {
		return false
	}
	reader := bufio.NewReader(conn)
	packetSize, err := binary.ReadUvarint(reader)
	if err != nil || packetSize < 2 || packetSize > 256*1024 {
		return false
	}
	response := make([]byte, int(packetSize))
	if _, err := io.ReadFull(reader, response); err != nil {
		return false
	}
	return validStatusResponse(response)
}

func validStatusResponse(response []byte) bool {
	packet := bytes.NewReader(response)
	packetID, err := binary.ReadUvarint(packet)
	if err != nil || packetID != 0 {
		return false
	}
	size, err := binary.ReadUvarint(packet)
	if err != nil || size != uint64(packet.Len()) {
		return false
	}
	var status struct {
		Version json.RawMessage
	}
	return json.Unmarshal(response[len(response)-int(size):], &status) == nil && len(status.Version) > 0
}
