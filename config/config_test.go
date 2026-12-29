package config

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadRegistryRPCSources(t *testing.T) {
	const validators = `
[[Validators]]
PrivateURL = "http://validator-1:8545"
[[Validators]]
PrivateURL = "http://validator-2:8545"
[[Validators]]
PrivateURL = "http://validator-1:8545"
`
	const registry = `
[Registry]
ContractAddress = "0x0000000000000000000000000000000000000001"
`
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(validators), 0600))
	defaults := Load(path)
	require.True(t, defaults.Registry.Enabled)
	require.Equal(t, "0xeE66031cD2E7E2c22C7beA0C67f5C2504e6CDe4b", defaults.Registry.ContractAddress.Hex())

	require.NoError(t, os.WriteFile(path, []byte(validators+registry), 0600))
	cfg := Load(path)
	require.True(t, cfg.Registry.Enabled)
	require.Equal(t, "0x0000000000000000000000000000000000000001", cfg.Registry.ContractAddress.Hex())
	require.Equal(t, []string{"http://validator-1:8545", "http://validator-2:8545"}, cfg.RegistrySources())
}

func TestLoadRegistryRequiresSourceOnlyWhenEnabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(`[Registry]
Enabled = true
ContractAddress = "0x0000000000000000000000000000000000000001"
`), 0600))
	require.PanicsWithValue(t, "registry: configure at least one Validators.PrivateURL", func() { Load(path) })
	require.NoError(t, os.WriteFile(path, []byte("[Registry]\nEnabled = false\n"), 0600))
	require.False(t, Load(path).Registry.Enabled)
}

func TestDefaultDebugListenAddrIsLoopback(t *testing.T) {
	host, _, err := net.SplitHostPort(defaultConfig.Debug.ListenAddr)
	if err != nil {
		t.Fatalf("invalid default debug listen address: %v", err)
	}

	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		t.Fatalf("default debug listener must use a loopback address, got %q", host)
	}
}
