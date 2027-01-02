package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sponsor"
	"gopkg.in/yaml.v3"
)

// ServiceConfig is the sponsor-service.yaml configuration.
type ServiceConfig struct {
	Listen string `yaml:"listen"`
	SUI    SUICfg `yaml:"sui"`
	MaxGas uint64 `yaml:"max_gas_per_tx"`
	// DailyGasLimit is counted in gas budgets, by UTC day.
	DailyGasLimit uint64 `yaml:"daily_gas_limit"`
	// UsagePath keeps today's used quota across restarts.
	UsagePath string `yaml:"usage_path"`
}

type SUICfg struct {
	RPC               string `yaml:"rpc"`
	KeypairPath       string `yaml:"keypair_path"`
	PackageID         string `yaml:"package_id"`
	SponsorRegistryID string `yaml:"sponsor_registry_id"`
}

func main() {
	configPath := flag.String("config", "sponsor-service.yaml", "path to config file")
	flag.Parse()

	log.SetPrefix("[sponsor] ")
	log.SetFlags(log.Ldate | log.Ltime | log.Lmsgprefix)

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	service, err := sponsor.NewService(sponsor.Config{
		SUI_RPC:         cfg.SUI.RPC,
		OrgWalletPath:   cfg.SUI.KeypairPath,
		AllowedPackages: []string{cfg.SUI.PackageID},
		MaxGasPerTx:     cfg.MaxGas,
		DailyGasLimit:   cfg.DailyGasLimit,
		UsagePath:       cfg.UsagePath,
	})
	if err != nil {
		log.Fatalf("start: %v", err)
	}
	defer service.Close()

	log.Printf("sponsor address: %s", service.Address())
	log.Printf("whitelisted package: %s", cfg.SUI.PackageID)
	log.Printf("listening on %s", cfg.Listen)
	server := &http.Server{Addr: cfg.Listen, Handler: service.Handler(), ReadHeaderTimeout: 10 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func loadConfig(path string) (*ServiceConfig, error) {
	cfg := &ServiceConfig{
		Listen: ":8081",
		SUI: SUICfg{
			RPC:         "https://fullnode.testnet.sui.io:443",
			KeypairPath: "~/.sui/sponsor.key",
		},
		MaxGas:        10000000,
		DailyGasLimit: 100000000,
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}

	// Validate required fields
	if cfg.SUI.PackageID == "" {
		return nil, fmt.Errorf("sui.package_id is required")
	}

	return cfg, nil
}
