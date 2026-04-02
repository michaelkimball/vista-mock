package shared

import (
	"sync"
	"time"
)

// RPCEvent records a single RPC call from either protocol.
type RPCEvent struct {
	Time       time.Time         `json:"time"`
	Protocol   string            `json:"protocol"`
	RemoteAddr string            `json:"remote_addr"`
	Context    string            `json:"context"`
	RPCName    string            `json:"rpc_name"`
	Params     []string          `json:"params"`
	ArrayParam map[string]string `json:"array_param"`
	Response   string            `json:"response"`
}

// EventLog is a fixed-capacity ring buffer of RPCEvents.
type EventLog struct {
	mu     sync.Mutex
	events []RPCEvent
	cap    int
	head   int
	count  int
}

// NewEventLog creates a new EventLog with the given capacity.
func NewEventLog(cap int) *EventLog {
	if cap <= 0 {
		cap = 500
	}
	return &EventLog{
		events: make([]RPCEvent, cap),
		cap:    cap,
	}
}

// Append adds an event to the ring buffer, overwriting the oldest when full.
func (l *EventLog) Append(e RPCEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events[l.head] = e
	l.head = (l.head + 1) % l.cap
	if l.count < l.cap {
		l.count++
	}
}

// All returns a copy of all events, newest first.
func (l *EventLog) All() []RPCEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	result := make([]RPCEvent, l.count)
	for i := 0; i < l.count; i++ {
		// head points to the next write slot, so head-1 is the newest
		idx := ((l.head - 1 - i) + l.cap) % l.cap
		result[i] = l.events[idx]
	}
	return result
}

// Clear removes all events from the log.
func (l *EventLog) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.head = 0
	l.count = 0
}
