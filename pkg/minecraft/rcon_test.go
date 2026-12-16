package minecraft

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadPacketBoundaries(t *testing.T) {
	var stream bytes.Buffer
	// Exercise both bounds back to back, including the signed auth failure ID.
	packets := []rconPacket{
		{ID: -1, Type: 2},
		{ID: 2, Type: rconTypeResponse, Body: strings.Repeat("🌍", 4096)},
	}
	for _, want := range packets {
		if err := sendPacket(&stream, want.ID, want.Type, want.Body); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range packets {
		got, err := readPacket(&stream)
		if err != nil {
			t.Fatal(err)
		}
		if *got != want {
			t.Fatalf("unexpected packet ID %d, type %d, body length %d", got.ID, got.Type, len(got.Body))
		}
	}
}

func TestReadPacketRejectsInvalidLengthBeforeBody(t *testing.T) {
	for _, length := range []int32{-1, 0, 9, maxRconReplyLength + 1} {
		var stream bytes.Buffer
		if err := binary.Write(&stream, binary.LittleEndian, length); err != nil {
			t.Fatal(err)
		}
		stream.WriteByte(0)
		got, err := readPacket(&stream)
		if err == nil || got != nil || stream.Len() != 1 {
			t.Errorf("length %d: expected rejection before reading the body, got packet %v, error %v, %d unread bytes", length, got, err, stream.Len())
		}
	}
}

func TestReadPacketRejectsMalformedFrames(t *testing.T) {
	var frame bytes.Buffer
	if err := sendPacket(&frame, 2, rconTypeResponse, "ok"); err != nil {
		t.Fatal(err)
	}
	data := frame.Bytes()
	for _, n := range []int{3, len(data) - 1} {
		if got, err := readPacket(bytes.NewReader(data[:n])); got != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("truncated to %d bytes: got %v, %v", n, got, err)
		}
	}
	for _, i := range []int{len(data) - 2, len(data) - 1} {
		frame := bytes.Clone(data)
		frame[i] = 1
		if got, err := readPacket(bytes.NewReader(frame)); got != nil || err == nil {
			t.Errorf("invalid terminator at %d: got %v, %v", i, got, err)
		}
	}
}
