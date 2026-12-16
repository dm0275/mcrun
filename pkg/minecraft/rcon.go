package minecraft

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"
	"unicode/utf8"
)

// RCON packet types.
const (
	rconTypeAuth     int32 = 3
	rconTypeCommand  int32 = 2
	rconTypeResponse int32 = 0

	// The length excludes its own prefix and includes the ID, type and two NULs.
	rconPacketOverhead = 4 + 4 + 2
	// Allow a 4096-character reply even when the server chunks before UTF-8 encoding.
	maxRconReplyLength = rconPacketOverhead + 4096*utf8.UTFMax
)

// SendRconCommand connects to the server via RCON, authenticates, and sends a command.
func SendRconCommand(host, port, password, command string) (string, error) {
	if command == "" {
		return "", fmt.Errorf("command is required")
	}

	address := net.JoinHostPort(host, port)
	conn, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return "", fmt.Errorf("failed to connect to RCON at %s: %w", address, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if err := sendPacket(conn, 1, rconTypeAuth, password); err != nil {
		return "", fmt.Errorf("failed to send auth packet: %w", err)
	}

	authResp, err := readPacket(conn)
	if err != nil {
		return "", fmt.Errorf("failed to read auth response: %w", err)
	}
	if authResp.ID == -1 {
		return "", fmt.Errorf("rcon authentication failed (check password)")
	}

	if err := sendPacket(conn, 2, rconTypeCommand, command); err != nil {
		return "", fmt.Errorf("failed to send command: %w", err)
	}

	resp, err := readPacket(conn)
	if err != nil {
		return "", fmt.Errorf("failed to read command response: %w", err)
	}

	return resp.Body, nil
}

type rconPacket struct {
	ID   int32
	Type int32
	Body string
}

func sendPacket(w io.Writer, id, pktType int32, body string) error {
	payload := bytes.Buffer{}
	if err := binary.Write(&payload, binary.LittleEndian, id); err != nil {
		return err
	}
	if err := binary.Write(&payload, binary.LittleEndian, pktType); err != nil {
		return err
	}
	payload.WriteString(body)
	payload.WriteByte(0x00)
	payload.WriteByte(0x00)

	length := int32(payload.Len())

	header := bytes.Buffer{}
	if err := binary.Write(&header, binary.LittleEndian, length); err != nil {
		return err
	}

	if _, err := w.Write(append(header.Bytes(), payload.Bytes()...)); err != nil {
		return err
	}
	return nil
}

func readPacket(r io.Reader) (*rconPacket, error) {
	var length int32
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return nil, err
	}
	if length < rconPacketOverhead || length > maxRconReplyLength {
		return nil, fmt.Errorf("invalid RCON packet length: %d", length)
	}

	data := make([]byte, length)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	if data[length-2] != 0 || data[length-1] != 0 {
		return nil, fmt.Errorf("invalid RCON packet terminator")
	}

	return &rconPacket{
		ID:   int32(binary.LittleEndian.Uint32(data[:4])),
		Type: int32(binary.LittleEndian.Uint32(data[4:8])),
		Body: string(data[8 : length-2]),
	}, nil
}
