package vistalink

import (
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

// ReadFrame reads one VistaLink framed message from conn.
// The frame is prefixed by a 5-byte ASCII decimal length field.
func ReadFrame(conn net.Conn) ([]byte, error) {
	lenBuf := make([]byte, 5)
	if _, err := io.ReadFull(conn, lenBuf); err != nil {
		return nil, err
	}
	length, err := strconv.Atoi(strings.TrimSpace(string(lenBuf)))
	if err != nil {
		return nil, fmt.Errorf("invalid frame length %q: %w", lenBuf, err)
	}
	payload := make([]byte, length)
	_, err = io.ReadFull(conn, payload)
	return payload, err
}

// WriteFrame writes a VistaLink framed message to conn.
func WriteFrame(conn net.Conn, payload []byte) error {
	header := fmt.Sprintf("%05d", len(payload))
	buf := make([]byte, 5+len(payload))
	copy(buf[:5], header)
	copy(buf[5:], payload)
	_, err := conn.Write(buf)
	return err
}
