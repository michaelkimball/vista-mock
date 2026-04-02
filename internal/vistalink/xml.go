package vistalink

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"sort"
)

const (
	msgTypeConnectRequest  = "gov.va.med.vistalink.adapter.spi.VistaLinkDuzConnectRequest"
	msgTypeRpcRequest      = "gov.va.med.vistalink.rpc.RpcRequest"
	msgTypeSystemRequest   = "gov.va.med.foundations.vistalink.system.request"
	msgTypeSecurityRequest = "gov.va.med.foundations.security.request"

	adapterVersion = "1.6"
)

// VistaLinkMsg is the top-level parsed VistaLink XML element.
// VistaLink uses two namespaces:
//   adapter messages: xmlns="http://www.va.gov/vistalink/adapter"
//   rpc messages:     xmlns="http://www.va.gov/vistalink/rpc"
// Both use <VistaLink> as the root element name with a messageType attribute.
type VistaLinkMsg struct {
	XMLName     xml.Name    `xml:"VistaLink"`
	MessageType string      `xml:"messageType,attr"`
	ConnectReq  *ConnectReq `xml:"ConnectRequest"`
	RpcReq      *RpcReq     `xml:"RpcRequest"`
	// Request is used by system and security message types.
	Request *GenericRequest `xml:"Request"`
}

// GenericRequest holds the type attribute from a <Request> element,
// used by system (initializeSocket) and security (AV.*) messages.
type GenericRequest struct {
	Type string `xml:"type,attr"`
}

// ConnectReq holds data from a VistaLink connect request.
type ConnectReq struct {
	DUZ           string `xml:"DUZ"`
	StationNumber string `xml:"StationNumber"`
}

// RpcReq holds data from a VistaLink RPC request.
type RpcReq struct {
	RpcName    string      `xml:"RpcName"`
	RpcContext string      `xml:"RpcContext"`
	Parameters []Parameter `xml:"Parameters>Parameter"`
}

// Parameter is one parameter element in a VistaLink RPC request.
type Parameter struct {
	Type         string       `xml:"type,attr"`
	Value        string       `xml:",chardata"`
	ListEntries  []ListEntry  `xml:"ListEntry"`
	ArrayEntries []ArrayEntry `xml:"ArrayEntry"`
}

// ListEntry is an indexed list entry in a Parameter.
type ListEntry struct {
	Index string `xml:"index,attr"`
	Value string `xml:",chardata"`
}

// ArrayEntry is a key-value entry in an array Parameter.
type ArrayEntry struct {
	Key   string `xml:"key,attr"`
	Value string `xml:",chardata"`
}

// ParseMsg unmarshals a raw VistaLink XML frame.
func ParseMsg(data []byte) (*VistaLinkMsg, error) {
	var msg VistaLinkMsg
	if err := xml.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("xml unmarshal: %w", err)
	}
	return &msg, nil
}

// BuildConnectResponse builds the XML ConnectResponse frame.
func BuildConnectResponse(duz, userName string) []byte {
	var escapedDuz, escapedUser bytes.Buffer
	xml.EscapeText(&escapedDuz, []byte(duz))
	xml.EscapeText(&escapedUser, []byte(userName))
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
		"<VistaLink messageType=\"gov.va.med.vistalink.adapter.spi.VistaLinkDuzConnectResponse\" version=\"%s\" xmlns=\"http://www.va.gov/vistalink/adapter\">\n"+
		"  <ConnectResponse>\n"+
		"    <Status>0</Status>\n"+
		"    <UserName>%s</UserName>\n"+
		"    <DUZ>%s</DUZ>\n"+
		"    <GreetingText>Connected to VistA Mock</GreetingText>\n"+
		"  </ConnectResponse>\n"+
		"</VistaLink>",
		adapterVersion,
		escapedUser.String(),
		escapedDuz.String(),
	)
	return []byte(xmlStr)
}

// BuildRpcResponse builds the XML RpcResponse frame with a string result.
func BuildRpcResponse(result string) []byte {
	var escaped bytes.Buffer
	xml.EscapeText(&escaped, []byte(result))
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
		"<VistaLink messageType=\"gov.va.med.vistalink.rpc.RpcResponse\" version=\"%s\" xmlns=\"http://www.va.gov/vistalink/rpc\">\n"+
		"  <RpcResponse>\n"+
		"    <ResultType>string</ResultType>\n"+
		"    <Results>%s</Results>\n"+
		"  </RpcResponse>\n"+
		"</VistaLink>",
		adapterVersion,
		escaped.String(),
	)
	return []byte(xmlStr)
}

// BuildErrorResponse builds an XML RpcResponse frame indicating a fault.
func BuildErrorResponse(msg string) []byte {
	var escaped bytes.Buffer
	xml.EscapeText(&escaped, []byte(msg))
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
		"<VistaLink messageType=\"gov.va.med.vistalink.rpc.RpcResponse\" version=\"%s\" xmlns=\"http://www.va.gov/vistalink/rpc\">\n"+
		"  <RpcResponse>\n"+
		"    <ResultType>error</ResultType>\n"+
		"    <Results>%s</Results>\n"+
		"  </RpcResponse>\n"+
		"</VistaLink>",
		adapterVersion,
		escaped.String(),
	)
	return []byte(xmlStr)
}

// BuildInitSocketResponse builds the XML response for an initializeSocket system request.
// The heartbeat rate and reauth timeout are in seconds; mJob is the M partition job number.
func BuildInitSocketResponse() []byte {
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>"+
		"<VistaLink messageType=\"gov.va.med.foundations.vistalink.system.response\" version=\"%s\""+
		" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\""+
		" xsi:noNamespaceSchemaLocation=\"vlSimpleResponse.xsd\">"+
		"<Response type=\"initializeSocket\" rate=\"300\" mJob=\"1\" reAuthSessionTimeout=\"3600\"/>"+
		"</VistaLink>",
		adapterVersion,
	)
	return []byte(xmlStr)
}

// BuildSecuritySetupResponse builds the XML response for an AV.SetupAndIntroText security request.
func BuildSecuritySetupResponse() []byte {
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>"+
		"<VistaLink messageType=\"gov.va.med.foundations.security.response\" version=\"%s\""+
		" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\""+
		" xsi:noNamespaceSchemaLocation=\"secSimpleResponse.xsd\">"+
		"<SecurityInfo version=\"1.0\"/>"+
		"<Response type=\"AV.SetupAndIntroText\" status=\"success\">"+
		"<SetupInfo serverName=\"VISTALINK\" volume=\"ROU\" uci=\"VAH\" device=\"MOCK\" dtime=\"300\" numberAttempts=\"3\"/>"+
		"<IntroText><![CDATA[Welcome to VistA Mock]]></IntroText>"+
		"</Response>"+
		"</VistaLink>",
		adapterVersion,
	)
	return []byte(xmlStr)
}

// BuildSecurityLogonResponse builds the XML response for an AV.Logon security request.
func BuildSecurityLogonResponse() []byte {
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>"+
		"<VistaLink messageType=\"gov.va.med.foundations.security.response\" version=\"%s\""+
		" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\""+
		" xsi:noNamespaceSchemaLocation=\"secSimpleResponse.xsd\">"+
		"<SecurityInfo version=\"1.0\"/>"+
		"<Response type=\"AV.Logon\" status=\"success\">"+
		"<PostSignInText><Line>VistA Mock Logon Successful</Line></PostSignInText>"+
		"</Response>"+
		"</VistaLink>",
		adapterVersion,
	)
	return []byte(xmlStr)
}

// BuildSecurityLogoutResponse builds the XML response for an AV.Logout security request.
func BuildSecurityLogoutResponse() []byte {
	xmlStr := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>"+
		"<VistaLink messageType=\"gov.va.med.foundations.security.response\" version=\"%s\""+
		" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\""+
		" xsi:noNamespaceSchemaLocation=\"secSimpleResponse.xsd\">"+
		"<SecurityInfo version=\"1.0\"/>"+
		"<Response type=\"AV.Logout\" status=\"success\"/>"+
		"</VistaLink>",
		adapterVersion,
	)
	return []byte(xmlStr)
}
func ExtractParams(req *RpcReq) (params []string, arrayParam map[string]string) {
	arrayParam = make(map[string]string)
	for _, p := range req.Parameters {
		switch p.Type {
		case "string":
			params = append(params, p.Value)
		case "list":
			// Sort list entries by index and append values in order.
			entries := make([]ListEntry, len(p.ListEntries))
			copy(entries, p.ListEntries)
			sort.Slice(entries, func(i, j int) bool {
				return entries[i].Index < entries[j].Index
			})
			for _, le := range entries {
				params = append(params, le.Value)
			}
		case "array":
			for _, ae := range p.ArrayEntries {
				arrayParam[ae.Key] = ae.Value
			}
		}
	}
	return
}
