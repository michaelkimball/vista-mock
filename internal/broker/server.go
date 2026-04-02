package broker

import (
	"fmt"
	"log"
	"net"

	"github.com/michaelkimball/vista-mock/internal/config"
	"github.com/michaelkimball/vista-mock/internal/shared"
)

// Serve starts the XWB broker TCP listener and accepts connections indefinitely.
func Serve(registry *config.Registry, eventLog *shared.EventLog) {
	addr := fmt.Sprintf(":%d", registry.Settings.BrokerPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("broker: listen on %s: %v", addr, err)
	}
	log.Printf("broker: listening on %s", addr)
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("broker: accept error: %v", err)
			continue
		}
		sess := NewSession(conn, registry, eventLog)
		go sess.Run()
	}
}
