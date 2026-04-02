package broker

import (
	"log"
	"net"
	"strings"
	"time"

	"github.com/michaelkimball/vista-mock/internal/config"
	"github.com/michaelkimball/vista-mock/internal/shared"
)

const (
	stateNew       = 0
	stateConnected = 1
	stateSignedOn  = 2
	stateReady     = 3
)

// Session manages a single XWB broker TCP connection.
type Session struct {
	conn     net.Conn
	registry *config.Registry
	eventLog *shared.EventLog
	context  string
	state    int
}

// NewSession creates a new broker Session for the given connection.
func NewSession(conn net.Conn, registry *config.Registry, eventLog *shared.EventLog) *Session {
	return &Session{conn: conn, registry: registry, eventLog: eventLog, state: stateNew}
}

// Run reads packets and dispatches them until the connection closes.
func (s *Session) Run() {
	defer s.conn.Close()
	for {
		rpcName, params, arrayParam, err := ReadPacket(s.conn)
		if err != nil {
			return
		}
		s.dispatch(rpcName, params, arrayParam)
	}
}

func (s *Session) dispatch(rpcName string, params []string, arrayParam map[string]string) {
	switch {
	case strings.HasPrefix(rpcName, "TCPConnect"):
		if err := WriteConnectAccept(s.conn); err != nil {
			log.Printf("broker: write accept: %v", err)
		}
		s.state = stateConnected

	case rpcName == "XUS SIGNON SETUP":
		if err := WriteBrokerResponse(s.conn, "0"); err != nil {
			log.Printf("broker: write signon setup: %v", err)
		}
		s.state = stateSignedOn

	case rpcName == "XUS AV CODE":
		// Accept any credentials; reply with a success string that does not contain
		// "Not a valid ACCESS CODE/VERIFY CODE pair".
		if err := WriteBrokerResponse(s.conn, "1"); err != nil {
			log.Printf("broker: write av code: %v", err)
		}
		s.state = stateSignedOn

	case rpcName == "XWB CREATE CONTEXT":
		if len(params) > 0 {
			s.context = params[0]
		}
		if err := WriteBrokerResponse(s.conn, "1"); err != nil {
			log.Printf("broker: write create context: %v", err)
		}
		s.state = stateReady

	case rpcName == "XWB GET VARIABLE VALUE":
		result := s.registry.Resolve("VEHU VIAB CONTEXT", rpcName, params, arrayParam)
		s.logAndReply(rpcName, params, arrayParam, result)

	default:
		result := s.registry.Resolve(s.context, rpcName, params, arrayParam)
		s.logAndReply(rpcName, params, arrayParam, result)
	}
}

func (s *Session) logAndReply(rpcName string, params []string, arrayParam map[string]string, result string) {
	s.eventLog.Append(shared.RPCEvent{
		Time:       time.Now(),
		Protocol:   "broker",
		RemoteAddr: s.conn.RemoteAddr().String(),
		Context:    s.context,
		RPCName:    rpcName,
		Params:     params,
		ArrayParam: arrayParam,
		Response:   result,
	})
	if err := WriteBrokerResponse(s.conn, result); err != nil {
		log.Printf("broker: write error: %v", err)
	}
}
