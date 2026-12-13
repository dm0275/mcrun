package minecraft

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestSharedLANAnnouncerRequiresOptIn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, mode := range []string{"", "off", "native"} {
		t.Setenv("MCRUN_LAN_DISCOVERY", mode)
		if err := AdvertiseLANInventory(ctx, "invalid URL", "invalid IP"); err != nil {
			t.Errorf("discovery mode %q should skip network setup: %v", mode, err)
		}
	}
}

func TestLANAnnouncerSharesPacedSocketAcrossWorlds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	var polls int
	var initial []int
	var lastSend time.Time
	var updated []int
	err := runLANAnnouncements(ctx, "192.0.2.10", func(context.Context) ([]LANWorld, error) {
		polls++
		if polls == 1 {
			return []LANWorld{{Name: "second", Port: 25566}, {Name: "first", Port: 25565},
				{Name: "another-interface", Port: 25567, HostIP: "192.0.2.11"}}, nil
		}
		return []LANWorld{{Name: "second", Port: 25566}, {Name: "new", Port: 25568}}, nil
	}, func(context.Context, string, int) bool {
		return true
	}, func(world LANWorld) error {
		if !lastSend.IsZero() && time.Since(lastSend) < lanSendSpacing {
			t.Errorf("broadcasts less than %v apart", lanSendSpacing)
		}
		lastSend = time.Now()
		if polls == 1 {
			initial = append(initial, world.Port)
		} else {
			updated = append(updated, world.Port)
			if len(updated) == 2 {
				cancel()
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(initial) < 2 || !reflect.DeepEqual(initial[:2], []int{25565, 25566}) {
		t.Fatalf("initial broadcasts = %v", initial)
	}
	if !reflect.DeepEqual(updated, []int{25566, 25568}) && !reflect.DeepEqual(updated, []int{25568, 25566}) {
		t.Fatalf("broadcasts after inventory refresh = %v", updated)
	}
}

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
