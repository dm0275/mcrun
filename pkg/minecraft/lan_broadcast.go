package minecraft

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"syscall"
	"time"
)

const lanDiscoveryPort = 4445

// AdvertiseLAN announces one Minecraft world while it answers status requests.
func AdvertiseLAN(ctx context.Context, world, bindIP string, port int) error {
	if err := ValidateWorldName(world); err != nil {
		return err
	}
	if port < 1 || port > maxTCPPort {
		return fmt.Errorf("invalid game port %d", port)
	}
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
	packet := []byte(fmt.Sprintf("[MOTD]%s[/MOTD][AD]%d[/AD]", world, port))
	timer := time.NewTicker(1500 * time.Millisecond)
	defer timer.Stop()
	for ctx.Err() == nil {
		if minecraftStatus(ctx, source.String(), port) && ctx.Err() == nil {
			if _, err := udp.WriteTo(packet, destination); err != nil {
				return fmt.Errorf("broadcast LAN announcement: %w", err)
			}
		}
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	return nil
}

func lanAddresses(bindIP string) (net.IP, net.IP, error) {
	source := net.ParseIP(bindIP).To4()
	if bindIP == "" {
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
