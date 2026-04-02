package main

import (
	"log"
	"os"
	"sync"

	"github.com/michaelkimball/vista-mock/internal/broker"
	"github.com/michaelkimball/vista-mock/internal/config"
	"github.com/michaelkimball/vista-mock/internal/logserver"
	"github.com/michaelkimball/vista-mock/internal/shared"
	"github.com/michaelkimball/vista-mock/internal/vistalink"
)

func main() {
	cfgPath := os.Getenv("VISTA_MOCK_CONFIG")
	if cfgPath == "" {
		cfgPath = "config/rpcs.yaml"
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	eventLog := shared.NewEventLog(cfg.Settings.LogBufferSize)

	go config.WatchConfig(cfgPath, cfg)

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		vistalink.Serve(cfg, eventLog)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		broker.Serve(cfg, eventLog)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		logserver.Serve(cfg, eventLog)
	}()

	wg.Wait()
}
