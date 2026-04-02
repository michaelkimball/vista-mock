package config

import (
	"os"

	"gopkg.in/yaml.v3"
)

// Settings holds server configuration loaded from YAML.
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

// Config is the top-level parsed YAML structure.
type Config struct {
	Settings    Settings              `yaml:"settings"`
	RPCs        map[string]RPCFixture `yaml:"rpcs"`
	DDRFixtures map[string]DDRFixture `yaml:"ddr_fixtures"`
}

// Registry wraps a loaded Config and exposes lookup methods.
type Registry struct {
	Config
}

// Load reads a YAML config file and returns a Registry.
func Load(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &Registry{Config: cfg}, nil
}

// Resolve returns the response string for a given context + rpcName + params.
// arrayParam is populated when the RPC was called with array-type parameters.
func (r *Registry) Resolve(context, rpcName string, params []string, arrayParam map[string]string) string {
	key := context + "/" + rpcName
	fixture, ok := r.RPCs[key]
	if !ok {
		return "" // unknown RPC: return empty
	}
	if fixture.Handler == "ddr_lister" {
		return r.ResolveDDRLister(arrayParam)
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
func (r *Registry) ResolveDDRLister(arrayParam map[string]string) string {
	fileNum := arrayParam["FILE"]
	if fixture, ok := r.DDRFixtures[fileNum]; ok {
		return fixture.Response
	}
	return "[Data]\n"
}
