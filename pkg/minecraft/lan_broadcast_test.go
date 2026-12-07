package minecraft

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
)

func TestIPv4Broadcast(t *testing.T) {
	for _, test := range []struct{ cidr, want string }{
		{"192.0.2.10/24", "192.0.2.255"},
		{"172.20.68.120/22", "172.20.71.255"},
		{"192.0.2.10/31", "<nil>"},
	} {
		ip, network, err := net.ParseCIDR(test.cidr)
		if err != nil {
			t.Fatal(err)
		}
		network.IP = ip
		if got := ipv4Broadcast(network).String(); got != test.want {
			t.Errorf("broadcast for %s is %s, want %s", test.cidr, got, test.want)
		}
	}
}

func TestMinecraftStatus(t *testing.T) {
	for _, test := range []struct {
		name, body string
		ready      bool
	}{
		{"status response", `{"version":{"name":"1.20.1","protocol":763}}`, true},
		{"other protocol", `{"other":true}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				conn, err := listener.AcceptTCP()
				if err != nil {
					return
				}
				defer conn.Close()
				// Read the handshake and status request before replying.
				var length [1]byte
				if _, err := io.ReadFull(conn, length[:]); err != nil {
					return
				}
				if _, err := io.CopyN(io.Discard, conn, int64(length[0])+2); err != nil {
					return
				}
				packet := binary.AppendUvarint([]byte{0}, uint64(len(test.body)))
				packet = append(packet, test.body...)
				conn.Write(append(binary.AppendUvarint(nil, uint64(len(packet))), packet...))
			}()
			if ready := minecraftStatus(context.Background(), "127.0.0.1", listener.Addr().(*net.TCPAddr).Port); ready != test.ready {
				t.Errorf("minecraftStatus = %t, want %t", ready, test.ready)
			}
		})
	}
}
