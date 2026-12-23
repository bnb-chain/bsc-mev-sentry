// Package registry synchronizes the sentry builder allowlist from the on-chain
// BuilderKeyRegistry contract (good-will-alliance/contracts/builder-key-registry).
package registry

import (
	"errors"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"github.com/bnb-chain/bsc-mev-sentry/node"
	"github.com/bnb-chain/bsc-mev-sentry/service"
)

const (
	// MainnetContractAddress is the BuilderKeyRegistry proxy on BSC mainnet.
	MainnetContractAddress = "0xeE66031cD2E7E2c22C7beA0C67f5C2504e6CDe4b"

	DefaultPollInterval = 10 * time.Minute
	// EmptyPollInterval bounds the wait for the first non-empty snapshot at startup.
	EmptyPollInterval = 3 * time.Second
	// Failed reads, including the first one at startup, retry with exponential
	// backoff between these bounds.
	MinRetryInterval = 2 * time.Second
	MaxRetryInterval = time.Minute
	// DefaultFetchTimeout bounds one RPC source attempt (dial + header + eth_call).
	DefaultFetchTimeout = 10 * time.Second
)

// Config is the [Registry] section of the sentry config file.
//
// Effective allowlist: latest registry set ∪ ExtraBuilders. The static [[Builders]] list is not used.
type Config struct {
	// Enabled turns on periodic synchronization. When false the static
	// [[Builders]] list is used exactly as before.
	Enabled bool
	// ContractAddress is the BuilderKeyRegistry proxy address on this network.
	ContractAddress common.Address
	// PollInterval between successful reads after startup. Zero uses
	// DefaultPollInterval. Reads are always taken at the finalized block, so a
	// change is visible one poll after finality.
	PollInterval service.Duration
	// ExtraBuilders are always accepted in addition to the registry set.
	ExtraBuilders []node.BuilderConfig
}

func (c *Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.ContractAddress == (common.Address{}) {
		return errors.New("registry: ContractAddress is required")
	}
	if c.PollInterval < 0 {
		return errors.New("registry: PollInterval must be positive")
	}
	return nil
}

func (c *Config) pollInterval() time.Duration {
	if c.PollInterval <= 0 {
		return DefaultPollInterval
	}
	return max(time.Duration(c.PollInterval), 10*time.Second)
}

// EffectivePollInterval applies the default and ten-second minimum for regular polls.
func (c *Config) EffectivePollInterval() time.Duration { return c.pollInterval() }
