package broker

import (
	"fmt"
	"io"
	"net"
)

const eot = byte(0x04)
const magic = "[XWB]"

// ReadPacket reads one XWB packet (bytes up to and including \x04) from conn.
// Returns the RPC name, ordered string params, and array params.
func ReadPacket(conn net.Conn) (rpcName string, params []string, arrayParam map[string]string, err error) {
	// Read bytes until EOT
	var buf []byte
	single := make([]byte, 1)
	for {
		_, e := io.ReadFull(conn, single)
		if e != nil {
			err = e
			return
		}
		if single[0] == eot {
			break
		}
		buf = append(buf, single[0])
	}
	rpcName, params, arrayParam, err = parsePacket(buf)
	return
}

func parsePacket(buf []byte) (rpcName string, params []string, arrayParam map[string]string, err error) {
	if len(buf) < 9 {
		err = fmt.Errorf("packet too short: %d bytes", len(buf))
		return
	}
	// Verify magic prefix "[XWB]"
	if string(buf[:5]) != magic {
		err = fmt.Errorf("bad magic: %q", buf[:5])
		return
	}
	// buf[5] = version byte ('1')
	// buf[6:9] = "130" (version suffix)
	pos := 9
	if pos >= len(buf) {
		err = fmt.Errorf("packet too short after magic")
		return
	}
	isConnect := buf[pos] == '4'
	if isConnect {
		pos++ // skip '4'
	} else {
		// skip '2', \x01, '1'
		pos += 3
	}

	// Read spack(name): 1-byte binary length + name bytes
	if pos >= len(buf) {
		err = fmt.Errorf("packet too short: missing spack name length")
		return
	}
	nameLen := int(buf[pos])
	pos++
	if pos+nameLen > len(buf) {
		err = fmt.Errorf("packet too short: name truncated")
		return
	}
	rpcName = string(buf[pos : pos+nameLen])
	pos += nameLen

	// Parse param section: starts with '5'
	if pos >= len(buf) || buf[pos] != '5' {
		// No params section (e.g. connect variant without param section)
		return
	}
	pos++ // skip '5'
	params, arrayParam = parseParams(buf, pos)
	return
}

func parseParams(buf []byte, pos int) (params []string, arrayParam map[string]string) {
	arrayParam = make(map[string]string)
	for pos < len(buf) {
		ptype := buf[pos]
		pos++
		switch ptype {
		case '4': // empty params marker, followed by 'f'
			if pos < len(buf) && buf[pos] == 'f' {
				pos++
			}
			return
		case 'f': // end of param list
			return
		case '0': // literal string param
			if pos+3 > len(buf) {
				return
			}
			length := lpackDecode(buf[pos : pos+3])
			pos += 3
			if pos+length > len(buf) {
				return
			}
			val := string(buf[pos : pos+length])
			pos += length
			params = append(params, val)
			// consume trailing 'f' for end of this param
			if pos < len(buf) && buf[pos] == 'f' {
				pos++
			}
		case '2': // array param
			for pos < len(buf) {
				// read key length (3-digit ASCII)
				if pos+3 > len(buf) {
					break
				}
				klen := lpackDecode(buf[pos : pos+3])
				pos += 3
				if klen == 0 {
					break
				}
				if pos+klen > len(buf) {
					break
				}
				key := string(buf[pos : pos+klen])
				pos += klen
				// read value length (3-digit ASCII)
				if pos+3 > len(buf) {
					break
				}
				vlen := lpackDecode(buf[pos : pos+3])
				pos += 3
				if pos+vlen > len(buf) {
					break
				}
				val := string(buf[pos : pos+vlen])
				pos += vlen
				arrayParam[key] = val
				// 't' = more entries, 'f' = end of array
				if pos < len(buf) {
					if buf[pos] == 't' {
						pos++
					} else if buf[pos] == 'f' {
						pos++
						break
					}
				}
			}
		}
	}
	return
}

// lpackDecode decodes a 3-byte ASCII decimal length field.
func lpackDecode(b []byte) int {
	n := 0
	for _, c := range b {
		n = n*10 + int(c-'0')
	}
	return n
}

// WriteBrokerResponse writes a broker response: \x00\x00 + result + \x04.
func WriteBrokerResponse(conn net.Conn, result string) error {
	buf := []byte{0x00, 0x00}
	buf = append(buf, []byte(result)...)
	buf = append(buf, eot)
	_, err := conn.Write(buf)
	return err
}

// WriteConnectAccept sends the "accept" response to a TCPConnect packet.
func WriteConnectAccept(conn net.Conn) error {
	_, err := conn.Write(append([]byte("accept"), eot))
	return err
}
