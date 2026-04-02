package vistalink

import (
	"log"
	"net"
	"time"

	"github.com/your-org/vista-mock/internal/config"
	"github.com/your-org/vista-mock/internal/shared"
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
	for {
		data, err := ReadFrame(s.conn)
		if err != nil {
			return
		}
		s.handleMessage(data)
	}
}

func (s *Session) handleMessage(data []byte) {
	msg, err := ParseMsg(data)
	if err != nil {
		log.Printf("vistalink: parse error from %s: %v", s.conn.RemoteAddr(), err)
		WriteFrame(s.conn, BuildErrorResponse("parse error"))
		return
	}

	switch msg.MessageType {
	case msgTypeConnectRequest:
		s.handleConnect(msg)
	case msgTypeRpcRequest:
		s.handleRpc(msg)
	default:
		log.Printf("vistalink: unknown messageType %q from %s", msg.MessageType, s.conn.RemoteAddr())
		WriteFrame(s.conn, BuildErrorResponse("unknown messageType"))
	}
}

func (s *Session) handleConnect(msg *VistaLinkMsg) {
	if err := WriteFrame(s.conn, BuildConnectResponse("100", "PROVIDER,VISTAJS")); err != nil {
		log.Printf("vistalink: write connect response: %v", err)
	}
}

func (s *Session) handleRpc(msg *VistaLinkMsg) {
	if msg.RpcReq == nil {
		WriteFrame(s.conn, BuildErrorResponse("missing RpcRequest body"))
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
		if err := WriteFrame(s.conn, BuildRpcResponse("1")); err != nil {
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

	if err := WriteFrame(s.conn, BuildRpcResponse(result)); err != nil {
		log.Printf("vistalink: write rpc response: %v", err)
	}
}
