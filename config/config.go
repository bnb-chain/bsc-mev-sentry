package config

import (
	"bufio"
	"fmt"
	"os"
	"reflect"
	"unicode"

	"github.com/naoina/toml"

	"github.com/ethereum/go-ethereum/common"

	"github.com/bnb-chain/bsc-mev-sentry/node"
	"github.com/bnb-chain/bsc-mev-sentry/registry"
	"github.com/bnb-chain/bsc-mev-sentry/service"
)

type Config struct {
	Service    service.Config
	Validators []node.ValidatorConfig
	// Builders is the static allowlist. It is ignored when Registry.Enabled.
	Builders []node.BuilderConfig
	// Registry optionally synchronizes Builders from the on-chain registry.
	Registry registry.Config

	Debug DebugConfig
	Log   LogConfig
}

// RegistrySources returns distinct validator RPC endpoints in configuration order.
func (c *Config) RegistrySources() []string {
	var urls []string
	seen := make(map[string]bool)
	for _, validator := range c.Validators {
		url := validator.PrivateURL
		if url != "" && !seen[url] {
			urls = append(urls, url)
			seen[url] = true
		}
	}
	return urls
}

func Load(file string) *Config {
	f, err := os.Open(file)
	if err != nil {
		panic(err)
	}

	defer f.Close()

	cfg := defaultConfig
	err = tomlSettings.NewDecoder(bufio.NewReader(f)).Decode(&cfg)
	// Add file name to errors that have a line number.
	if _, ok := err.(*toml.LineError); ok {
		panic(err)
	}
	if err := cfg.Registry.Validate(); err != nil {
		panic(err)
	}
	if cfg.Registry.Enabled && len(cfg.RegistrySources()) == 0 {
		panic("registry: configure at least one Validators.PrivateURL")
	}
	return &cfg
}

// TomlSettings - These settings ensure that TOML keys use the same names as Go struct fields.
var tomlSettings = toml.Config{
	NormFieldName: func(rt reflect.Type, key string) string {
		return key
	},
	FieldToKey: func(rt reflect.Type, field string) string {
		return field
	},
	MissingField: func(rt reflect.Type, field string) error {
		link := ""
		if unicode.IsUpper(rune(rt.Name()[0])) && rt.PkgPath() != "main" {
			link = fmt.Sprintf(", see https://godoc.org/%s#%s for available fields", rt.PkgPath(), rt.Name())
		}
		_, _ = fmt.Fprintf(os.Stderr, "field '%s' is not defined in %s%s\n", field, rt.String(), link)
		return nil
	},
}

type DebugConfig struct {
	ListenAddr string
}

type LogConfig struct {
	// RootDir is the directory for log files.
	// If empty, logs are written to stderr only.
	RootDir string

	Level string
}

var defaultConfig = Config{
	Registry: registry.Config{
		Enabled:         true,
		ContractAddress: common.HexToAddress(registry.MainnetContractAddress),
	},
	Debug: DebugConfig{
		ListenAddr: "127.0.0.1:6060",
	},
	Log: LogConfig{
		RootDir: "./logs",
		Level:   "debug",
	},
}
