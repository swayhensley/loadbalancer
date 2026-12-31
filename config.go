package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config holds the settings from config.json.
type Config struct {
	Listen             string   `json:"listen"`               // where visitors come in
	AdminListen        string   `json:"admin_listen"`         // where only we look at the numbers
	Servers            []string `json:"servers"`              // the servers that do the real work
	HealthPath         string   `json:"health_path"`          // the page we ask for to see if a server works
	HealthEverySeconds float64  `json:"health_every_seconds"` // how often we ask
	RequestsPerSecond  float64  `json:"requests_per_second"`  // for each visitor; 0 means no limit
	Burst              float64  `json:"burst"`                // how many a visitor may send at once
}

// LoadConfig reads the settings and checks them, so a mistake is found at the start and not at 3 am.
func LoadConfig(file string) (Config, error) {
	config := Config{Listen: ":8080", AdminListen: "127.0.0.1:9090", HealthPath: "/healthz", HealthEverySeconds: 2}
	data, err := os.ReadFile(file)
	if err != nil {
		return config, err
	}
	reader := json.NewDecoder(strings.NewReader(string(data)))
	reader.DisallowUnknownFields() // a misspelled setting is an error, not silently ignored
	if err := reader.Decode(&config); err != nil {
		return config, fmt.Errorf("%s: %w", file, err)
	}
	switch {
	case len(config.Servers) == 0:
		return config, errors.New("servers: add at least one")
	case !strings.HasPrefix(config.HealthPath, "/"):
		return config, errors.New("health_path must start with /")
	case config.HealthEverySeconds <= 0:
		return config, errors.New("health_every_seconds must be more than 0")
	case config.RequestsPerSecond < 0 || (config.RequestsPerSecond > 0 && config.Burst < 1):
		return config, errors.New("requests_per_second can't be negative, and burst must be 1 or more")
	}
	return config, nil
}

// HealthEvery gives the time between health checks in the form Go's timers want.
func (c Config) HealthEvery() time.Duration {
	return time.Duration(c.HealthEverySeconds * float64(time.Second))
}
