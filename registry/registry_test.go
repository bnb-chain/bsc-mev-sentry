package registry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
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

// ---------------------------------------------------------------------------
// Fingerprint / Merge / Diff
// ---------------------------------------------------------------------------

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

func TestMerge_EmptyInputs(t *testing.T) {
	require.Empty(t, Merge(nil, nil))
	require.Equal(t, []node.BuilderConfig{{Address: a1, URL: "x"}}, Merge(nil, []node.BuilderConfig{{Address: a1, URL: "x"}}))
}

func TestDiff(t *testing.T) {
	prev := []Builder{b(a1, "", ""), b(a2, "", "")}
	next := []Builder{b(a2, "", ""), b(a3, "", "")}
	added, removed := Diff(prev, next)
	require.Equal(t, []common.Address{a3}, added)
	require.Equal(t, []common.Address{a1}, removed)

	added, removed = Diff(nil, next)
	require.Len(t, added, 2)
	require.Empty(t, removed)
}

// ---------------------------------------------------------------------------
// Client: ABI round trip through a fake backend
// ---------------------------------------------------------------------------

type fakeBackend struct {
	header    *headerLite
	headerErr error
	output    []byte
	callErr   error
	gotHash   common.Hash
	gotTo     common.Address
	gotNumber *big.Int
	capOutput []byte
	capErr    error
	capHash   common.Hash
	capTo     common.Address
	capCalls  int
}

func (f *fakeBackend) HeaderByNumber(_ context.Context, number *big.Int) (*headerLite, error) {
	f.gotNumber = number
	return f.header, f.headerErr
}

func (f *fakeBackend) CallContractAtHash(_ context.Context, msg ethereum.CallMsg, blockHash common.Hash) ([]byte, error) {
	if bytes.Equal(msg.Data, registryABI.Methods["defaultMaxKeys"].ID) {
		f.capHash, f.capTo = blockHash, *msg.To
		f.capCalls++
		if f.capOutput != nil || f.capErr != nil {
			return f.capOutput, f.capErr
		}
		return common.LeftPadBytes([]byte{4}, 32), nil
	}
	f.gotHash = blockHash
	f.gotTo = *msg.To
	return f.output, f.callErr
}

func packBuilders(t *testing.T, builders []Builder) []byte {
	t.Helper()
	out, err := registryABI.Methods["getBuilders"].Outputs.Pack(builders)
	require.NoError(t, err)
	return out
}

func TestClient_FetchDecodesContractOutput(t *testing.T) {
	contract := common.HexToAddress("0x00000000000000000000000000000000000c0de")
	want := []Builder{
		b(a1, "https://dublin.builder.example", "blockrazor"),
		b(a2, "https://puissant-builder.48.club", "48club"),
	}
	fb := &fakeBackend{
		header: &headerLite{Number: big.NewInt(52_000_000), Hash: common.HexToHash("0xabc")},
		output: packBuilders(t, want),
	}
	c := NewClient(fb, contract)

	snap, err := c.Fetch(context.Background())
	require.NoError(t, err)
	require.Equal(t, want, snap.Builders)
	require.Equal(t, uint64(52_000_000), snap.BlockNumber)
	require.Equal(t, common.HexToHash("0xabc"), snap.BlockHash)
	require.Equal(t, Fingerprint(want), snap.Fingerprint)
	require.False(t, snap.FetchedAt.IsZero())

	// Pinned to the resolved block hash, addressed to the contract, using the finalized tag.
	require.Equal(t, common.HexToHash("0xabc"), fb.gotHash)
	require.Equal(t, contract, fb.gotTo)
	require.Equal(t, rpc.FinalizedBlockNumber.Int64(), fb.gotNumber.Int64())
	require.Equal(t, 1, fb.capCalls)
	require.Equal(t, fb.gotHash, fb.capHash, "both reads must use the same finalized block")
	require.Equal(t, contract, fb.capTo)
}

func TestClient_FetchErrors(t *testing.T) {
	contract := common.HexToAddress("0xc0de")
	hdr := &headerLite{Number: big.NewInt(1), Hash: common.HexToHash("0x1")}

	_, err := NewClient(&fakeBackend{headerErr: errors.New("rpc down")}, contract).Fetch(context.Background())
	require.ErrorContains(t, err, "resolve block tag")

	_, err = NewClient(&fakeBackend{header: hdr, callErr: errors.New("boom")}, contract).Fetch(context.Background())
	require.ErrorContains(t, err, "eth_call")

	// No code at address: eth_call returns empty output, not an error.
	_, err = NewClient(&fakeBackend{header: hdr, output: nil}, contract).Fetch(context.Background())
	require.ErrorContains(t, err, "ContractAddress")

	_, err = NewClient(&fakeBackend{header: hdr, output: []byte{1, 2, 3}}, contract).Fetch(context.Background())
	require.ErrorContains(t, err, "decode")
}

// The status RPC is public. A failed read must never surface the node URL that
// the underlying *url.Error carries.
func TestSyncer_StatusNeverExposesNodeURL(t *testing.T) {
	const secretURL = "http://10.200.31.36:8545"
	urlErr := &url.Error{Op: "Post", URL: secretURL, Err: errors.New("dial tcp: connection refused")}
	require.Contains(t, urlErr.Error(), secretURL, "precondition: raw error does contain the URL")

	hdr := &headerLite{Number: big.NewInt(1), Hash: common.HexToHash("0x1")}
	cases := []struct {
		name    string
		backend *fakeBackend
		class   string
	}{
		{"header fails", &fakeBackend{headerErr: urlErr}, "resolve_block_failed"},
		{"call fails", &fakeBackend{header: hdr, callErr: urlErr}, "eth_call_failed"},
		{"no code", &fakeBackend{header: hdr, output: nil}, "no_code_at_address"},
		{"garbage", &fakeBackend{header: hdr, output: []byte{1, 2, 3}}, "decode_failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reader := NewClient(c.backend, common.Address{1})
			s, _, state := newSyncer(reader, Config{}, nil)
			s.SyncOnce(context.Background())
			st := state.Snapshot()
			require.Equal(t, c.class, st.LastError)
			require.NotContains(t, st.LastError, secretURL)
			require.NotContains(t, st.LastError, "10.200")
		})
	}
}

func TestErrorClass(t *testing.T) {
	require.Equal(t, "", ErrorClass(nil))
	require.Equal(t, "timeout", ErrorClass(fmt.Errorf("%w: %w", ErrCall, context.DeadlineExceeded)))
	require.Equal(t, "eth_call_failed", ErrorClass(fmt.Errorf("%w: %w", ErrCall, errors.New("x"))))
	require.Equal(t, "fetch_failed", ErrorClass(errors.New("something else")))
}

func TestClient_FetchEmptyRegistryIsNotAnError(t *testing.T) {
	fb := &fakeBackend{
		header: &headerLite{Number: big.NewInt(1), Hash: common.HexToHash("0x1")},
		output: packBuilders(t, []Builder{}),
	}
	snap, err := NewClient(fb, common.Address{1}).Fetch(context.Background())
	require.NoError(t, err)
	require.Empty(t, snap.Builders) // the syncer decides what to do with it
}

// ---------------------------------------------------------------------------
// Syncer semantics
// ---------------------------------------------------------------------------

type fakeReader struct {
	snaps []*Snapshot
	errs  []error
	i     int
}

func (f *fakeReader) Fetch(context.Context) (*Snapshot, error) {
	defer func() { f.i++ }()
	var err error
	if f.i < len(f.errs) {
		err = f.errs[f.i]
	}
	var s *Snapshot
	if f.i < len(f.snaps) {
		s = f.snaps[f.i]
	}
	return s, err
}

func snapOf(block uint64, builders ...Builder) *Snapshot {
	return &Snapshot{Builders: builders, BlockNumber: block, Fingerprint: Fingerprint(builders)}
}

func newSyncer(reader Reader, cfg Config, staticSet map[common.Address]node.Builder) (*Syncer, *service.BuilderSet, *service.RegistryState) {
	set := service.NewBuilderSet(staticSet)
	state := service.NewRegistryState(true, cfg.ContractAddress, len(staticSet))
	return NewSyncer(&cfg, reader, set, state), set, state
}

func addrs(set *service.BuilderSet) map[common.Address]bool {
	out := map[common.Address]bool{}
	for _, a := range set.Addresses() {
		out[a] = true
	}
	return out
}

func TestSyncer_FirstReadReplacesStaticSet(t *testing.T) {
	static := map[common.Address]node.Builder{a4: node.NewBuilder(node.BuilderConfig{Address: a4, URL: "static"})}
	reader := &fakeReader{snaps: []*Snapshot{snapOf(100, b(a1, "u1", "n"), b(a2, "u2", "n"))}}
	s, set, state := newSyncer(reader, Config{}, static)

	require.Equal(t, "static", state.Snapshot().Source)
	require.Equal(t, ResultApplied, s.SyncOnce(context.Background()))

	require.Equal(t, map[common.Address]bool{a1: true, a2: true}, addrs(set), "static a4 is gone once registry is authoritative")
	st := state.Snapshot()
	require.Equal(t, "registry", st.Source)
	require.Equal(t, uint64(100), st.BlockNumber)
	require.Equal(t, 2, st.BuilderCount)
	require.Equal(t, Fingerprint([]Builder{b(a1, "u1", "n"), b(a2, "u2", "n")}), st.Fingerprint)
}

func TestSyncer_ErrorKeepsPreviousSet(t *testing.T) {
	static := map[common.Address]node.Builder{a4: node.NewBuilder(node.BuilderConfig{Address: a4})}
	reader := &fakeReader{
		snaps: []*Snapshot{nil, snapOf(6, b(a1, "u", "n")), nil},
		errs:  []error{errors.New("rpc timeout"), nil, errors.New("again")},
	}
	s, set, state := newSyncer(reader, Config{}, static)

	// 1) error before any success: static set stays
	require.Equal(t, ResultError, s.SyncOnce(context.Background()))
	require.Equal(t, map[common.Address]bool{a4: true}, addrs(set))
	require.Equal(t, "static", state.Snapshot().Source)
	require.Equal(t, "fetch_failed", state.Snapshot().LastError)

	// 2) success: registry applied
	require.Equal(t, ResultApplied, s.SyncOnce(context.Background()))
	require.Equal(t, map[common.Address]bool{a1: true}, addrs(set))

	// 3) error after success: registry set stays, source remains "registry"
	require.Equal(t, ResultError, s.SyncOnce(context.Background()))
	require.Equal(t, map[common.Address]bool{a1: true}, addrs(set))
	require.Equal(t, "registry", state.Snapshot().Source)
}

func TestSyncer_RejectsInconsistentFinalizedSnapshots(t *testing.T) {
	ctx := context.Background()
	registered := snapOf(190, b(a1, "u1", "builder"))
	revoked := snapOf(200)
	revoked.BlockHash = common.HexToHash("0x200a")
	conflicting := snapOf(200, registered.Builders...)
	conflicting.BlockHash = common.HexToHash("0x200b")
	next := snapOf(201, b(a2, "u2", "builder"))

	for _, tc := range []struct {
		name string
		snap *Snapshot
	}{
		{"older block", registered},
		{"older block with unchanged list", snapOf(199)},
		{"same height with different hash", conflicting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &fakeReader{snaps: []*Snapshot{registered, revoked, tc.snap, revoked, next}}
			s, set, state := newSyncer(reader, Config{}, nil)
			require.Equal(t, ResultApplied, s.SyncOnce(ctx))
			require.Equal(t, ResultApplied, s.SyncOnce(ctx))

			require.Equal(t, ResultError, s.SyncOnce(ctx))
			require.False(t, set.Allowed(a1))
			require.Same(t, revoked, s.last)
			status := state.Snapshot()
			require.Equal(t, revoked.BlockNumber, status.BlockNumber)
			require.Equal(t, revoked.BlockHash, status.BlockHash)
			require.Equal(t, "inconsistent_finalized_snapshot", status.LastError)

			require.Equal(t, ResultUnchanged, s.SyncOnce(ctx))
			require.Equal(t, ResultApplied, s.SyncOnce(ctx))
			require.True(t, set.Allowed(a2))
			require.Empty(t, state.Snapshot().LastError)
		})
	}
}

func TestSyncer_WaitsForNonEmptyRegistryThenAppliesEmptyList(t *testing.T) {
	ctx := context.Background()
	cfg := Config{ExtraBuilders: []node.BuilderConfig{{Address: a3, URL: "mine"}}}
	reader := &fakeReader{snaps: []*Snapshot{
		snapOf(1), snapOf(2), snapOf(3, b(a1, "url1", "builder")),
		snapOf(4), snapOf(5), snapOf(6, b(a2, "url2", "builder")),
	}}
	s, set, state := newSyncer(reader, cfg, nil)
	for i := 0; i < 2; i++ {
		require.Equal(t, ResultEmpty, s.SyncOnce(ctx))
		require.Zero(t, set.Len(), "local extra builders cannot bootstrap admission")
		select {
		case <-s.Ready():
			t.Fatal("empty registry signaled readiness")
		default:
		}
	}

	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	select {
	case <-s.Ready():
	default:
		t.Fatal("non-empty registry did not signal readiness")
	}
	require.True(t, set.Allowed(a1))
	for i, result := range []Result{ResultApplied, ResultUnchanged} {
		require.Equal(t, result, s.SyncOnce(ctx))
		require.Equal(t, map[common.Address]bool{a3: true}, addrs(set))
		require.False(t, set.Allowed(a1))
		st := state.Snapshot()
		require.Equal(t, uint64(4+i), st.BlockNumber)
		require.Equal(t, 1, st.BuilderCount)
		require.Empty(t, st.LastError)
	}

	require.Equal(t, ResultApplied, s.SyncOnce(ctx))
	require.Equal(t, map[common.Address]bool{a2: true, a3: true}, addrs(set))
	require.Empty(t, state.Snapshot().LastError)
}

func TestSyncer_NextDelay(t *testing.T) {
	s, _, _ := newSyncer(&fakeReader{}, Config{}, nil)

	var got []time.Duration
	for i := 0; i < 7; i++ {
		got = append(got, s.nextDelay(ResultError))
	}
	require.Equal(t, []time.Duration{
		2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second,
		32 * time.Second, time.Minute, time.Minute,
	}, got)

	require.Equal(t, DefaultPollInterval, s.nextDelay(ResultApplied))
	require.Equal(t, MinRetryInterval, s.nextDelay(ResultError), "success resets the backoff")

	require.Equal(t, EmptyPollInterval, s.nextDelay(ResultEmpty))

	short, _, _ := newSyncer(&fakeReader{}, Config{PollInterval: service.Duration(250 * time.Millisecond)}, nil)
	require.Equal(t, 2*time.Second, short.nextDelay(ResultError))
	require.Equal(t, 4*time.Second, short.nextDelay(ResultError))
	require.Equal(t, 8*time.Second, short.nextDelay(ResultError))
	require.Equal(t, 10*time.Second, short.nextDelay(ResultError), "retries are capped at the effective interval")
	require.Equal(t, 3*time.Second, short.nextDelay(ResultEmpty))

	require.Equal(t, 10*time.Second, short.nextDelay(ResultApplied))
}

func TestSyncer_UnchangedFingerprintDoesNotRebuild(t *testing.T) {
	same := []Builder{b(a1, "u1", "n")}
	reader := &fakeReader{snaps: []*Snapshot{snapOf(10, same...), snapOf(11, same...)}}
	s, set, _ := newSyncer(reader, Config{}, nil)

	require.Equal(t, ResultApplied, s.SyncOnce(context.Background()))
	before, _ := set.Lookup(a1)
	require.Equal(t, ResultUnchanged, s.SyncOnce(context.Background()))
	after, _ := set.Lookup(a1)
	require.Same(t, before, after, "same fingerprint must not touch the allowlist")
}

func TestSyncer_AddsExtraBuilders(t *testing.T) {
	cfg := Config{
		ExtraBuilders: []node.BuilderConfig{{Address: a3, URL: "mine"}},
	}
	reader := &fakeReader{snaps: []*Snapshot{snapOf(1, b(a1, "u1", "n"), b(a2, "u2", "n"))}}
	s, set, state := newSyncer(reader, cfg, nil)

	require.Equal(t, ResultApplied, s.SyncOnce(context.Background()))
	require.Equal(t, map[common.Address]bool{a1: true, a2: true, a3: true}, addrs(set))
	require.Equal(t, 3, state.Snapshot().BuilderCount, "status reports the effective count, not the raw registry count")
}

func TestSyncer_ChangeReplacesOnlyChangedBuilders(t *testing.T) {
	reader := &fakeReader{snaps: []*Snapshot{
		snapOf(1, b(a1, "https://one.example", "n"), b(a2, "https://two.example", "n")),
		snapOf(2, b(a1, "https://one.example", "n"), b(a2, "https://two.example/new", "n"), b(a3, "", "n")),
	}}
	s, set, _ := newSyncer(reader, Config{}, nil)

	require.Equal(t, ResultApplied, s.SyncOnce(context.Background()))
	keep, _ := set.Lookup(a1)
	replace, _ := set.Lookup(a2)

	require.Equal(t, ResultApplied, s.SyncOnce(context.Background()))
	keep2, _ := set.Lookup(a1)
	replace2, _ := set.Lookup(a2)
	_, hasA3 := set.Lookup(a3)

	require.Same(t, keep, keep2, "unchanged (addr,url) reuses the existing builder")
	require.NotSame(t, replace, replace2, "changed url gets a fresh builder")
	require.True(t, hasA3)
}

// ---------------------------------------------------------------------------
// Config
// ---------------------------------------------------------------------------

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
