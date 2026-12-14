package registry

import (
	"bytes"
	"context"
	"errors"
	"math/big"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/bnb-chain/bsc-mev-sentry/node"
	"github.com/bnb-chain/bsc-mev-sentry/service"
)

var (
	a1 = common.HexToAddress("0x0000000000000000000000000000000000000a01")
	a2 = common.HexToAddress("0x0000000000000000000000000000000000000a02")
	a3 = common.HexToAddress("0x0000000000000000000000000000000000000a03")
	a4 = common.HexToAddress("0x0000000000000000000000000000000000000a04")
)

func b(addr common.Address, url, name string) Builder {
	return Builder{Addr: addr, URL: url, Name: name}
}

func TestFingerprint_OrderIndependentAndContentSensitive(t *testing.T) {
	x := []Builder{b(a1, "u1", "n"), b(a2, "u2", "n")}
	y := []Builder{b(a2, "u2", "n"), b(a1, "u1", "n")}
	require.Equal(t, Fingerprint(x), Fingerprint(y), "order must not matter")

	z := []Builder{b(a1, "u1-changed", "n"), b(a2, "u2", "n")}
	require.NotEqual(t, Fingerprint(x), Fingerprint(z), "url change must be visible")

	w := []Builder{b(a1, "u1", "other"), b(a2, "u2", "n")}
	require.NotEqual(t, Fingerprint(x), Fingerprint(w), "name change must be visible")
	require.NotEqual(t, Fingerprint(nil), Fingerprint(x))
}

func TestMerge_ExtraBuildersPreserveRegistryEntries(t *testing.T) {
	base := []Builder{
		b(a1, "http://r1.example", "n"),
		b(a2, "https://r2.example/report", "n"),
		b(a3, "ws://r3.example", "n"),
	}
	extra := []node.BuilderConfig{
		{Address: a4, URL: "x4"},
		{Address: a1, URL: "x1"},
		{Address: a3, URL: "https://local.example"},
	}

	got := Merge(base, extra)

	require.Equal(t, []node.BuilderConfig{
		{Address: a1, URL: "http://r1.example"},
		{Address: a2, URL: "https://r2.example/report"},
		{Address: a3},
		{Address: a4, URL: "x4"},
	}, got)
}

func TestMerge_InvalidReportURLKeepsBuilder(t *testing.T) {
	for _, endpoint := range []string{"", "/builder.ipc", "https:///report", "https://%zz"} {
		got := Merge([]Builder{b(a1, endpoint, "builder")}, nil)
		require.Equal(t, []node.BuilderConfig{{Address: a1}}, got, "endpoint %q", endpoint)
	}
}

type fakeBackend struct {
	t         *testing.T
	header    *headerLite
	contract  common.Address
	output    []byte
	capOutput []byte
}

func (f *fakeBackend) HeaderByNumber(_ context.Context, number *big.Int) (*headerLite, error) {
	f.t.Helper()
	require.Equal(f.t, rpc.FinalizedBlockNumber.Int64(), number.Int64())
	return f.header, nil
}

func (f *fakeBackend) CallContractAtHash(_ context.Context, msg ethereum.CallMsg, hash common.Hash) ([]byte, error) {
	f.t.Helper()
	require.Equal(f.t, f.header.Hash, hash)
	require.Equal(f.t, &f.contract, msg.To)
	if bytes.Equal(msg.Data, registryABI.Methods["defaultMaxKeys"].ID) {
		return f.capOutput, nil
	}
	require.Equal(f.t, registryABI.Methods["getBuilders"].ID, msg.Data)
	return f.output, nil
}

func packBuilders(t *testing.T, builders []Builder) []byte {
	t.Helper()
	out, err := registryABI.Methods["getBuilders"].Outputs.Pack(builders)
	require.NoError(t, err)
	return out
}

func TestClient_FetchDecodesContractOutput(t *testing.T) {
	ctx := context.Background()
	want := []Builder{b(a1, "https://builder.example", "builder")}
	backend := &fakeBackend{
		t:         t,
		header:    &headerLite{Number: big.NewInt(100), Hash: common.HexToHash("0xabc")},
		contract:  a3,
		output:    packBuilders(t, want),
		capOutput: common.LeftPadBytes([]byte{4}, 32),
	}
	client := NewClient(backend, backend.contract)
	snap, err := client.Fetch(ctx)
	require.NoError(t, err)
	require.Equal(t, want, snap.Builders)
	require.Equal(t, uint64(100), snap.BlockNumber)
	require.Equal(t, backend.header.Hash, snap.BlockHash)
	require.Equal(t, Fingerprint(want), snap.Fingerprint)

	backend.output = packBuilders(t, nil)
	snap, err = client.Fetch(ctx)
	require.NoError(t, err)
	require.Empty(t, snap.Builders)

	// An uninitialized implementation also returns an empty builder list.
	backend.capOutput = make([]byte, 32)
	_, err = client.Fetch(ctx)
	require.ErrorIs(t, err, ErrNotRegistry)
}

type validatorRegistryRPC struct{ builders hexutil.Bytes }

func (v *validatorRegistryRPC) GetBlockByNumber(_ rpc.BlockNumber, _ bool) *types.Header {
	return &types.Header{Number: big.NewInt(100), Difficulty: big.NewInt(1)}
}

func (v *validatorRegistryRPC) Call(args struct{ Input hexutil.Bytes }, _ rpc.BlockNumberOrHash) (hexutil.Bytes, error) {
	switch {
	case bytes.Equal(args.Input, registryABI.Methods["getBuilders"].ID):
		return v.builders, nil
	case bytes.Equal(args.Input, registryABI.Methods["defaultMaxKeys"].ID):
		return common.LeftPadBytes([]byte{4}, 32), nil
	default:
		return nil, errors.New("unexpected registry call")
	}
}

func TestFallbackReader_SelfSignedValidatorHTTPS(t *testing.T) {
	want := []Builder{b(a1, "https://builder.example", "builder")}
	server := rpc.NewServer()
	t.Cleanup(server.Stop)
	require.NoError(t, server.RegisterName("eth", &validatorRegistryRPC{builders: packBuilders(t, want)}))
	validator := httptest.NewTLSServer(server)
	t.Cleanup(validator.Close)

	reader := NewFallbackReader([]string{validator.URL}, a3)
	t.Cleanup(reader.Close)
	snapshot, err := reader.Fetch(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, snapshot.Builders)
}

func snapOf(block uint64, builders ...Builder) *Snapshot {
	return &Snapshot{Builders: builders, BlockNumber: block, Fingerprint: Fingerprint(builders)}
}

func newSyncer(reader Reader, cfg Config) (*Syncer, *service.BuilderSet, *service.RegistryState) {
	set := service.NewBuilderSet(nil)
	state := service.NewRegistryState(true, cfg.ContractAddress, 0)
	return NewSyncer(&cfg, reader, set, state), set, state
}

func TestSyncer_WaitsForNonEmptyRegistryThenAppliesEmptyList(t *testing.T) {
	ctx := context.Background()
	cfg := Config{ExtraBuilders: []node.BuilderConfig{{Address: a3}}}
	snap := snapOf(1)
	var readErr error
	reader := readerFunc(func(context.Context) (*Snapshot, error) { return snap, readErr })
	s, set, state := newSyncer(reader, cfg)
	require.Equal(t, ResultEmpty, s.SyncOnce(ctx))
	require.Zero(t, set.Len(), "local extra builders cannot bootstrap admission")
	select {
	case <-s.Ready():
		t.Fatal("empty registry signaled readiness")
	default:
	}

	snap = snapOf(2, b(a1, "https://builder.example", "builder"))
	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	select {
	case <-s.Ready():
	default:
		t.Fatal("non-empty registry did not signal readiness")
	}
	require.ElementsMatch(t, []common.Address{a1, a3}, set.Addresses())

	snap = nil
	readErr = &url.Error{Op: "Post", URL: "http://private-validator", Err: context.DeadlineExceeded}
	require.Equal(t, ResultError, s.SyncOnce(ctx))
	require.ElementsMatch(t, []common.Address{a1, a3}, set.Addresses())
	require.Equal(t, uint64(2), state.Snapshot().BlockNumber)
	require.Equal(t, "timeout", state.Snapshot().LastError)

	readErr = nil
	snap = snapOf(3)
	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	require.Equal(t, []common.Address{a3}, set.Addresses())
	require.Empty(t, state.Snapshot().LastError)
}

func TestSyncer_RejectsInconsistentFinalizedSnapshots(t *testing.T) {
	ctx := context.Background()
	registered := snapOf(190, b(a1, "", "builder"))
	revoked := snapOf(200)
	revoked.BlockHash = common.HexToHash("0x200a")
	conflicting := snapOf(200, registered.Builders...)
	conflicting.BlockHash = common.HexToHash("0x200b")

	snap := registered
	reader := readerFunc(func(context.Context) (*Snapshot, error) { return snap, nil })
	s, set, state := newSyncer(reader, Config{})
	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	snap = snapOf(199)
	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	snap = revoked
	require.Equal(t, ResultUnchanged, s.SyncOnce(ctx))

	for _, invalid := range []*Snapshot{registered, snapOf(199), conflicting} {
		snap = invalid
		require.Equal(t, ResultError, s.SyncOnce(ctx))
		require.False(t, set.Allowed(a1))
		require.Equal(t, revoked.BlockNumber, state.Snapshot().BlockNumber)
		require.Equal(t, revoked.BlockHash, state.Snapshot().BlockHash)
	}
	snap = snapOf(201, b(a2, "", "builder"))
	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	require.True(t, set.Allowed(a2))
}

func TestConfig_Validate(t *testing.T) {
	require.NoError(t, (&Config{}).Validate(), "disabled config needs nothing")

	c := Config{Enabled: true}
	require.ErrorContains(t, c.Validate(), "ContractAddress")
	c.ContractAddress = a1
	require.NoError(t, c.Validate())

	require.Equal(t, DefaultPollInterval, (&Config{}).EffectivePollInterval())
	c.PollInterval = service.Duration(5 * time.Second)
	require.Equal(t, 10*time.Second, c.EffectivePollInterval())
	for _, interval := range []time.Duration{10 * time.Second, 15 * time.Second} {
		c.PollInterval = service.Duration(interval)
		require.Equal(t, interval, c.EffectivePollInterval())
	}
}
