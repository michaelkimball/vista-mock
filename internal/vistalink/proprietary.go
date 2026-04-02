package vistalink

import (
	"fmt"
	"strconv"
	"strings"
)

// isProprietary returns true if data is a VLJ proprietary RPC frame.
// Proprietary frames start with two ASCII decimal digits (the sink-name length),
// unlike XML frames which start with '<'.
func isProprietary(data []byte) bool {
	return len(data) >= 2 && data[0] >= '0' && data[0] <= '9'
}

// proprietaryFrame holds the extracted fields from a VLJ proprietary RPC frame.
type proprietaryFrame struct {
	rpcName    string
	params     []string
	arrayParam map[string]string
}

// parseProprietary parses a VLJ proprietary RPC frame (used by the J2EE VistaLink connector
// after authentication). The format, with debug=off, is:
//
//	[2-char ASCII decimal nameLen][nameLen bytes sink name]["0" debug]["5" padLen]
//	[padLen-prefixed VLV][padLen-prefixed RHV][padLen-prefixed RPV]
//	[padLen-prefixed rpcName][padLen-prefixed rpcContext(encrypted)]
//	[padLen-prefixed RTO]
//	[padLen-prefixed SEC][padLen-prefixed DIV]
//	[padLen-prefixed RAS state] [padLen-prefixed extra RAS if not "authenticated"]
//	[padLen-prefixed PMS (param count)]
//	For each param: [padLen-prefixed TYP][padLen-prefixed POS][padLen-prefixed VAL]
func parseProprietary(data []byte) (*proprietaryFrame, error) {
	pos := 0

	readN := func(n int) (string, error) {
		if pos+n > len(data) {
			return "", fmt.Errorf("proprietary: unexpected EOF reading %d bytes at pos %d", n, pos)
		}
		s := string(data[pos : pos+n])
		pos += n
		return s, nil
	}

	// 1. Sink name length (2 ASCII digits).
	nameLenStr, err := readN(2)
	if err != nil {
		return nil, err
	}
	nameLen, err := strconv.Atoi(nameLenStr)
	if err != nil {
		return nil, fmt.Errorf("proprietary: bad name length %q", nameLenStr)
	}

	// 2. Sink name (ignored — expected "XOB RPC").
	if _, err = readN(nameLen); err != nil {
		return nil, err
	}

	// 3. Debug flag (1 byte, '0' = off).
	debugByte, err := readN(1)
	if err != nil {
		return nil, err
	}
	debugOn := debugByte == "1"

	// 4. Pad length (1 byte ASCII digit, e.g. '5').
	padLenChar, err := readN(1)
	if err != nil {
		return nil, err
	}
	padLen, err := strconv.Atoi(padLenChar)
	if err != nil {
		return nil, fmt.Errorf("proprietary: bad padLen char %q", padLenChar)
	}

	// readField reads one padLen-prefixed field.
	// With debug=off the stream is just: [padLen bytes length][length bytes value].
	// With debug=on there is a "LABEL=" prefix before the length, which we strip.
	readField := func() (string, error) {
		if debugOn {
			// skip "LABEL=" — read until '=' then read the normal padded field
			for pos < len(data) && data[pos] != '=' {
				pos++
			}
			pos++ // consume '='
		}
		lenStr, err := readN(padLen)
		if err != nil {
			return "", err
		}
		// The length is right-justified with leading zeros; trim them.
		fieldLen, err := strconv.Atoi(strings.TrimLeft(lenStr, "0"))
		if err != nil && strings.TrimLeft(lenStr, "0") != "" {
			return "", fmt.Errorf("proprietary: bad field length %q", lenStr)
		}
		if fieldLen == 0 {
			return "", nil
		}
		return readN(fieldLen)
	}

	skip := func() error {
		_, err := readField()
		return err
	}

	// Fields in order (debug=off, positional):
	// VLV, RHV, RPV — skip
	for i := 0; i < 3; i++ {
		if err := skip(); err != nil {
			return nil, err
		}
	}

	// RPC name
	rpcName, err := readField()
	if err != nil {
		return nil, err
	}

	// RCX (encrypted context) — skip
	if err := skip(); err != nil {
		return nil, err
	}

	// RTO — skip
	if err := skip(); err != nil {
		return nil, err
	}

	// SEC, DIV — skip
	if err := skip(); err != nil {
		return nil, err
	}
	if err := skip(); err != nil {
		return nil, err
	}

	// RAS state
	rasState, err := readField()
	if err != nil {
		return nil, err
	}

	// If not fully authenticated, one extra RAS field is sent (e.g. DUZ, appProxyName).
	if rasState != "authenticated" {
		if err := skip(); err != nil {
			return nil, err
		}
	}

	// PMS — param count
	pmsStr, err := readField()
	if err != nil {
		return nil, err
	}
	pmsStr = strings.TrimLeft(pmsStr, "0")
	paramCount := 0
	if pmsStr != "" {
		paramCount, err = strconv.Atoi(pmsStr)
		if err != nil {
			return nil, fmt.Errorf("proprietary: bad param count %q", pmsStr)
		}
	}

	// Params: each is TYP, POS, VAL triplet for simple types.
	// Array/list params (TYP="array") use a different structure; we skip them.
	var params []string
	arrayParam := make(map[string]string)

	for i := 0; i < paramCount; i++ {
		typ, err := readField()
		if err != nil {
			return nil, err
		}
		// POS: ordinal position for string params, ignored for list params
		// (actual list entries follow as sub-entries after VAL).
		if _, err = readField(); err != nil {
			return nil, err
		}
		val, err := readField()
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(strings.TrimRight(typ, ",")) {
		case "array", "list", "mult", "global":
			// VAL is the count of named sub-entries that immediately follow.
			// Each sub-entry is: [padLen key-len][key][padLen val-len][val]
			count := 0
			if s := strings.TrimLeft(val, "0"); s != "" {
				count, _ = strconv.Atoi(s)
			}
			for j := 0; j < count; j++ {
				subKey, err := readField()
				if err != nil {
					return nil, fmt.Errorf("proprietary: list sub-entry %d key: %w", j, err)
				}
				subVal, err := readField()
				if err != nil {
					return nil, fmt.Errorf("proprietary: list sub-entry %d val: %w", j, err)
				}
				arrayParam[subKey] = subVal
			}
		default:
			params = append(params, val)
		}
	}

	return &proprietaryFrame{
		rpcName:    rpcName,
		params:     params,
		arrayParam: arrayParam,
	}, nil
}

// BuildVljRpcResponse builds the XML response expected by VLJ's RpcResponseFactory.
// The format must exactly match MOST_COMMON_HEADER + type + MOST_COMMON_MIDDLE + result + MOST_COMMON_ENDING.
func BuildVljRpcResponse(result string) []byte {
	// Result must not contain "]]>" (CDATA end sequence). Escape it if needed.
	result = strings.ReplaceAll(result, "]]>", "]]]]><![CDATA[>")
	s := `<?xml version="1.0" encoding="utf-8" ?>` +
		`<VistaLink messageType="gov.va.med.foundations.rpc.response" version="1.6"` +
		` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"` +
		` xsi:noNamespaceSchemaLocation="rpcResponse.xsd">` +
		`<Response type="string" ><![CDATA[` + result + `]]></Response></VistaLink>`
	return []byte(s)
}
