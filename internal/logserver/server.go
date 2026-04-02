package logserver

import (
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/michaelkimball/vista-mock/internal/config"
	"github.com/michaelkimball/vista-mock/internal/shared"
)

// Serve starts the HTTP log viewer server.
func Serve(registry *config.Registry, eventLog *shared.EventLog) {
	mux := http.NewServeMux()

	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			eventLog.Clear()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		events := eventLog.All()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><head><title>VistA Mock — RPC Log</title></head><body>`)
		fmt.Fprintf(w, `<h1>VistA Mock — RPC Log</h1>`)
		fmt.Fprintf(w, `<p><a href="/log.json">JSON</a> | <form method="POST" action="/log/clear" style="display:inline"><button>Clear</button></form></p>`)
		fmt.Fprintf(w, `<table border="1"><tr><th>Time</th><th>Proto</th><th>Remote</th><th>Context</th><th>RPC</th><th>Params</th><th>Response (first 200)</th></tr>`)
		for _, e := range events {
			resp := e.Response
			if len(resp) > 200 {
				resp = resp[:200] + "..."
			}
			paramStr := strings.Join(e.Params, ", ")
			for k, v := range e.ArrayParam {
				paramStr += fmt.Sprintf(" %s=%s", k, v)
			}
			fmt.Fprintf(w, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
				e.Time.Format(time.RFC3339),
				html.EscapeString(e.Protocol),
				html.EscapeString(e.RemoteAddr),
				html.EscapeString(e.Context),
				html.EscapeString(e.RPCName),
				html.EscapeString(paramStr),
				html.EscapeString(resp),
			)
		}
		fmt.Fprintf(w, `</table></body></html>`)
	})

	mux.HandleFunc("/log.json", func(w http.ResponseWriter, r *http.Request) {
		events := eventLog.All()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(events)
	})

	mux.HandleFunc("/log/clear", func(w http.ResponseWriter, r *http.Request) {
		eventLog.Clear()
		http.Redirect(w, r, "/log", http.StatusSeeOther)
	})

	addr := fmt.Sprintf(":%d", registry.Settings.LogPort)
	log.Printf("logserver: listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("logserver: %v", err)
	}
}
