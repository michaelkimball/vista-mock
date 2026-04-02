package vistalink

import (
	"log"
	"net"
	"time"

	"github.com/michaelkimball/vista-mock/internal/config"
	"github.com/michaelkimball/vista-mock/internal/shared"
)

// Session manages a single VistaLink TCP connection.
type Session struct {
	conn     net.Conn
	registry *config.Registry
	eventLog *shared.EventLog
	context  string // current RPC context for this connection
}

// NewSession creates a new Session for the given connection.
func NewSession(conn net.Conn, registry *config.Registry, eventLog *shared.EventLog) *Session {
	return &Session{conn: conn, registry: registry, eventLog: eventLog}
}

// Run processes frames until the connection closes.
func (s *Session) Run() {
	defer s.conn.Close()
	remote := s.conn.RemoteAddr().String()
	for {
		data, err := ReadFrame(s.conn)
		if err != nil {
			return
		}
		log.Printf("vistalink: RECV from %s:\n%s", remote, data)
		s.handleMessage(data)
	}
}

// writeFrame wraps WriteFrame and logs the payload before sending.
func (s *Session) writeFrame(payload []byte) error {
	log.Printf("vistalink: SEND to %s:\n%s", s.conn.RemoteAddr(), payload)
	return WriteFrame(s.conn, payload)
}

func (s *Session) handleMessage(data []byte) {
	// VLJ proprietary RPC frames start with two ASCII decimal digits (the sink-name length),
	// whereas all XML frames start with '<'.
	if isProprietary(data) {
		s.handleProprietaryRpc(data)
		return
	}

	msg, err := ParseMsg(data)
	if err != nil {
		log.Printf("vistalink: parse error from %s: %v", s.conn.RemoteAddr(), err)
		s.writeFrame(BuildErrorResponse("parse error"))
		return
	}

	switch msg.MessageType {
	case msgTypeSystemRequest:
		s.handleSystemRequest(msg)
	case msgTypeSecurityRequest:
		s.handleSecurityRequest(msg)
	case msgTypeConnectRequest:
		s.handleConnect(msg)
	case msgTypeRpcRequest:
		s.handleRpc(msg)
	default:
		log.Printf("vistalink: unknown messageType %q from %s", msg.MessageType, s.conn.RemoteAddr())
		s.writeFrame(BuildErrorResponse("unknown messageType"))
	}
}

func (s *Session) handleProprietaryRpc(data []byte) {
	frame, err := parseProprietary(data)
	if err != nil {
		log.Printf("vistalink: proprietary parse error from %s: %v", s.conn.RemoteAddr(), err)
		s.writeFrame(BuildVljRpcResponse(""))
		return
	}

	result := s.registry.Resolve(s.context, frame.rpcName, frame.params, frame.arrayParam)

	s.eventLog.Append(shared.RPCEvent{
		Time:       time.Now(),
		Protocol:   "vistalink",
		RemoteAddr: s.conn.RemoteAddr().String(),
		Context:    s.context,
		RPCName:    frame.rpcName,
		Params:     frame.params,
		ArrayParam: frame.arrayParam,
		Response:   result,
	})

	if err := s.writeFrame(BuildVljRpcResponse(result)); err != nil {
		log.Printf("vistalink: write proprietary rpc response: %v", err)
	}
}

func (s *Session) handleSystemRequest(msg *VistaLinkMsg) {
	reqType := ""
	if msg.Request != nil {
		reqType = msg.Request.Type
	}
	if reqType != "initializeSocket" {
		log.Printf("vistalink: unknown system request type %q from %s", reqType, s.conn.RemoteAddr())
		s.writeFrame( BuildErrorResponse("unknown system request type"))
		return
	}
	if err := s.writeFrame( BuildInitSocketResponse()); err != nil {
		log.Printf("vistalink: write initSocket response: %v", err)
	}
}

func (s *Session) handleSecurityRequest(msg *VistaLinkMsg) {
	reqType := ""
	if msg.Request != nil {
		reqType = msg.Request.Type
	}
	switch reqType {
	case "AV.SetupAndIntroText":
		if err := s.writeFrame( BuildSecuritySetupResponse()); err != nil {
			log.Printf("vistalink: write security setup response: %v", err)
		}
	case "AV.Logon":
		if err := s.writeFrame( BuildSecurityLogonResponse()); err != nil {
			log.Printf("vistalink: write security logon response: %v", err)
		}
	case "AV.Logout":
		// Acknowledge logout; the connection will close naturally.
		if err := s.writeFrame( BuildSecurityLogoutResponse()); err != nil {
			log.Printf("vistalink: write security logout response: %v", err)
		}
	default:
		log.Printf("vistalink: unknown security request type %q from %s", reqType, s.conn.RemoteAddr())
		s.writeFrame( BuildErrorResponse("unknown security request type: "+reqType))
	}
}

func (s *Session) handleConnect(msg *VistaLinkMsg) {
	if err := s.writeFrame( BuildConnectResponse("100", "PROVIDER,VISTAJS")); err != nil {
		log.Printf("vistalink: write connect response: %v", err)
	}
}

func (s *Session) handleRpc(msg *VistaLinkMsg) {
	if msg.RpcReq == nil {
		s.writeFrame( BuildErrorResponse("missing RpcRequest body"))
		return
	}
	req := msg.RpcReq
	rpcName := req.RpcName

	// Determine context: use request context if non-empty, fall back to session context.
	ctx := req.RpcContext
	if ctx == "" {
		ctx = s.context
	}

	params, arrayParam := ExtractParams(req)

	// Handle XWB SET CONTEXT specially.
	if rpcName == "XWB SET CONTEXT" {
		if len(params) > 0 {
			s.context = params[0]
		}
		if err := s.writeFrame( BuildRpcResponse("1")); err != nil {
			log.Printf("vistalink: write set context response: %v", err)
		}
		return
	}

	result := s.registry.Resolve(ctx, rpcName, params, arrayParam)

	s.eventLog.Append(shared.RPCEvent{
		Time:       time.Now(),
		Protocol:   "vistalink",
		RemoteAddr: s.conn.RemoteAddr().String(),
		Context:    ctx,
		RPCName:    rpcName,
		Params:     params,
		ArrayParam: arrayParam,
		Response:   result,
	})

	if err := s.writeFrame( BuildRpcResponse(result)); err != nil {
		log.Printf("vistalink: write rpc response: %v", err)
	}
}
