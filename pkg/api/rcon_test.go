package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

func TestRconCommandReplies(t *testing.T) {
	authOK := rconFrame(1, 2, "")
	short := binary.LittleEndian.AppendUint32(nil, 9)
	oversized := binary.LittleEndian.AppendUint32(nil, 10+(16<<10)+1)
	badTerminator := rconFrame(2, 0, "invalid")
	badTerminator[len(badTerminator)-1] = 1

	for _, tc := range []struct {
		name      string
		replies   [][]byte
		status    int
		wantError string
	}{
		{"success", [][]byte{authOK, rconFrame(2, 0, "online")}, http.StatusOK, ""},
		{"short auth frame", [][]byte{short}, http.StatusBadGateway, "failed to read auth response: invalid RCON packet length"},
		{"authentication denied", [][]byte{rconFrame(-1, 2, "")}, http.StatusBadGateway, "authentication failed"},
		{"oversized command reply", [][]byte{authOK, oversized}, http.StatusBadGateway, "failed to read command response: invalid RCON packet length"},
		{"invalid command terminator", [][]byte{authOK, badTerminator}, http.StatusBadGateway, "invalid RCON packet terminator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MCRUN_DIR", t.TempDir())
			t.Setenv("MCRUN_RCON_HOST", "127.0.0.1")
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			cfg := minecraft.NewMinecraftConfig()
			cfg.WorldName = "rcon-test"
			cfg.EnableRcon = true
			cfg.RconPort = fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
			cfg.RconPassword = "test-password"
			if err := minecraft.SetupDirectories(cfg); err != nil {
				t.Fatal(err)
			}
			if err := minecraft.SaveServerMetadata(cfg); err != nil {
				t.Fatal(err)
			}

			server := NewServer("127.0.0.1", 0)
			var logs bytes.Buffer
			server.logger.SetOutput(&logs)
			done := make(chan error, 1)
			go func() { done <- serveRconReplies(listener, tc.replies) }()
			req := httptest.NewRequest(http.MethodPost, "/servers/rcon-test/rcon", strings.NewReader(`{"command":"list"}`))
			res := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(res, req)
			listener.Close() // Unblock Accept if the handler returned before dialing.
			if strings.Contains(logs.String(), cfg.RconPassword) || strings.Contains(res.Body.String(), cfg.RconPassword) {
				t.Fatal("RCON password appeared in the request log or HTTP response")
			}
			if tc.wantError != "" && !strings.Contains(logs.String(), "rcon command failed") {
				t.Fatal("expected an RCON failure log")
			}
			if err := <-done; err != nil {
				t.Fatalf("test peer: %v, HTTP response: %s", err, res.Body)
			}
			var body struct {
				Response string `json:"response"`
				Error    string `json:"error"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if res.Code != tc.status {
				t.Fatalf("got HTTP %d, want %d: %s", res.Code, tc.status, res.Body)
			}
			if tc.wantError == "" {
				if body.Response != "online" || body.Error != "" {
					t.Errorf("unexpected command response: %s", res.Body)
				}
			} else if !strings.Contains(body.Error, tc.wantError) || body.Response != "" {
				t.Errorf("expected error containing %q without command output, got %s", tc.wantError, res.Body)
			}
		})
	}
}

func serveRconReplies(listener net.Listener, replies [][]byte) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	requests := [][]byte{rconFrame(1, 3, "test-password"), rconFrame(2, 2, "list")}
	for i, reply := range replies {
		request := make([]byte, len(requests[i]))
		if _, err := io.ReadFull(conn, request); err != nil {
			return err
		}
		if !bytes.Equal(request, requests[i]) {
			return fmt.Errorf("unexpected RCON request %d", i+1)
		}
		if _, err := conn.Write(reply); err != nil {
			return err
		}
	}
	return nil
}

func rconFrame(id, kind int32, body string) []byte {
	frame := binary.LittleEndian.AppendUint32(nil, uint32(10+len(body)))
	frame = binary.LittleEndian.AppendUint32(frame, uint32(id))
	frame = binary.LittleEndian.AppendUint32(frame, uint32(kind))
	frame = append(frame, body...)
	return append(frame, 0, 0)
}
