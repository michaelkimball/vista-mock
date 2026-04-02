package config

import (
	"log"
	"os"
	"sync"

	"gopkg.in/yaml.v3"
)

// Settings holds server configuration loaded from YAML.
// These values are fixed at startup; ports cannot be hot-reloaded because
// listeners are already bound.
type Settings struct {
	VistaLinkPort int    `yaml:"vistalink_port"`
	BrokerPort    int    `yaml:"broker_port"`
	LogPort       int    `yaml:"log_port"`
	Station       string `yaml:"station"`
	LogBufferSize int    `yaml:"log_buffer_size"`
}

// ConditionalEntry is a param-matched response override.
type ConditionalEntry struct {
	MatchParam int    `yaml:"match_param"`
	MatchValue string `yaml:"match_value"`
	Response   string `yaml:"response"`
}

// RPCFixture holds the fixture data for a single RPC key.
type RPCFixture struct {
	Description string             `yaml:"description"`
	Handler     string             `yaml:"handler"`
	Response    string             `yaml:"response"`
	Conditional []ConditionalEntry `yaml:"conditional"`
}

// DDRFixture holds the fixture data for a DDR LISTER sub-dispatch by file number.
type DDRFixture struct {
	Description string `yaml:"description"`
	Response    string `yaml:"response"`
}

// rawConfig is the top-level parsed YAML structure.
type rawConfig struct {
	Settings    Settings              `yaml:"settings"`
	RPCs        map[string]RPCFixture `yaml:"rpcs"`
	DDRFixtures map[string]DDRFixture `yaml:"ddr_fixtures"`
}

// Registry exposes thread-safe RPC lookups. Settings is fixed at startup;
// RPCs and DDRFixtures are atomically swapped on hot-reload.
type Registry struct {
	Settings Settings

	mu     sync.RWMutex
	rpcs   map[string]RPCFixture
	ddrFix map[string]DDRFixture
}

// Load reads a YAML config file and returns a Registry.
func Load(path string) (*Registry, error) {
	cfg, err := parseFile(path)
	if err != nil {
		return nil, err
	}
	return &Registry{
		Settings: cfg.Settings,
		rpcs:     cfg.RPCs,
		ddrFix:   cfg.DDRFixtures,
	}, nil
}

// Reload re-reads the YAML config file and atomically replaces the RPC and DDR
// fixture tables. Settings (ports, station) are intentionally not updated.
func (r *Registry) Reload(path string) error {
	cfg, err := parseFile(path)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.rpcs = cfg.RPCs
	r.ddrFix = cfg.DDRFixtures
	r.mu.Unlock()
	log.Printf("config: reloaded %s", path)
	return nil
}

func parseFile(path string) (*rawConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg rawConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Resolve returns the response string for a given context + rpcName + params.
// arrayParam is populated when the RPC was called with array-type parameters.
func (r *Registry) Resolve(context, rpcName string, params []string, arrayParam map[string]string) string {
	r.mu.RLock()
	rpcs := r.rpcs
	ddrFix := r.ddrFix
	r.mu.RUnlock()

	key := context + "/" + rpcName
	fixture, ok := rpcs[key]
	if !ok {
		return "" // unknown RPC: return empty
	}
	if fixture.Handler == "ddr_lister" {
		fileNum := arrayParam["FILE"]
		if f, ok := ddrFix[fileNum]; ok {
			return f.Response
		}
		return "[Data]\n"
	}
	// Check conditional overrides (MatchParam is 1-based)
	for _, cond := range fixture.Conditional {
		idx := cond.MatchParam - 1 // convert to 0-based
		if idx >= 0 && idx < len(params) && params[idx] == cond.MatchValue {
			return cond.Response
		}
	}
	return fixture.Response
}

// ResolveDDRLister dispatches a DDR LISTER call based on the FILE array param.
// Kept for compatibility; Resolve handles DDR internally.
func (r *Registry) ResolveDDRLister(arrayParam map[string]string) string {
	r.mu.RLock()
	ddrFix := r.ddrFix
	r.mu.RUnlock()

	fileNum := arrayParam["FILE"]
	if fixture, ok := ddrFix[fileNum]; ok {
		return fixture.Response
	}
	return "[Data]\n"
}
