package vistalink

import (
	"bytes"
	"fmt"
	"net"
)

// eot is the End-of-Transmission character used by VistaLink to delimit messages.
const eot = '\u0004'

// ReadFrame reads one VistaLink message from conn.
// Messages are terminated by the EOT character (0x04).
func ReadFrame(conn net.Conn) ([]byte, error) {
	var buf []byte
	tmp := make([]byte, 512)
	for {
		n, err := conn.Read(tmp)
		if n > 0 {
			if idx := bytes.IndexByte(tmp[:n], eot); idx >= 0 {
				buf = append(buf, tmp[:idx]...)
				return buf, nil
			}
			buf = append(buf, tmp[:n]...)
		}
		if err != nil {
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, fmt.Errorf("read: %w", err)
		}
	}
}

// WriteFrame writes a VistaLink message to conn, appending the EOT terminator.
func WriteFrame(conn net.Conn, payload []byte) error {
	buf := make([]byte, len(payload)+1)
	copy(buf, payload)
	buf[len(payload)] = eot
	_, err := conn.Write(buf)
	return err
}
