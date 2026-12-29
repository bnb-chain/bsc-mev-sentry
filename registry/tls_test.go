package registry

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	buildertypes "github.com/ethereum/go-ethereum/core/types/builder"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/bnb-chain/bsc-mev-sentry/node"
)

func TestBidAndRegistryShareValidatorTLSClient(t *testing.T) {
	builders, err := registryABI.Methods["getBuilders"].Outputs.Pack([]Builder{b(a1, "https://builder.example", "builder")})
	require.NoError(t, err)
	capacity, err := registryABI.Methods["defaultMaxKeys"].Outputs.Pack(big.NewInt(10))
	require.NoError(t, err)
	header := &types.Header{Number: big.NewInt(42), Difficulty: big.NewInt(1)}
	rpcServer := rpc.NewServer()
	require.NoError(t, rpcServer.RegisterName("eth", &tlsRegistryService{header, builders, capacity}))
	require.NoError(t, rpcServer.RegisterName("mev", &tlsBidService{}))
	server := httptest.NewTLSServer(rpcServer)
	defer server.Close()
	defer rpcServer.Stop()

	// An opted-out validator must not change a subsequent validator's policy,
	// even when both point to the same endpoint.
	for _, tc := range []struct {
		name string
		skip bool
	}{
		{name: "verify by default"},
		{name: "explicit opt-out", skip: true},
		{name: "another validator still verifies"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := node.NewValidatorHTTPClient(tc.skip)
			defer client.CloseIdleConnections()
			bidClient, err := node.DialValidatorRPC(context.Background(), server.URL, client)
			require.NoError(t, err)
			defer bidClient.Close()
			reader := NewFallbackReaderWithSources([]RPCSource{{URL: server.URL, HTTPClient: client}}, a2)
			defer reader.Close()

			hash, bidErr := bidClient.SendBid(context.Background(), buildertypes.BidArgs{})
			snapshot, registryErr := reader.Fetch(context.Background())
			if tc.skip {
				require.NoError(t, bidErr)
				require.NoError(t, registryErr)
				require.Equal(t, common.HexToHash("0x1234"), hash)
				require.Equal(t, uint64(42), snapshot.BlockNumber)
				require.Equal(t, header.Hash(), snapshot.BlockHash)
				require.Equal(t, a1, snapshot.Builders[0].Addr)
			} else {
				var certErr x509.UnknownAuthorityError
				require.ErrorAs(t, bidErr, &certErr)
				require.ErrorAs(t, registryErr, &certErr)
			}
		})
	}

	reader := NewFallbackReader([]string{server.URL}, a2)
	defer reader.Close()
	_, err = reader.Fetch(context.Background())
	var certErr x509.UnknownAuthorityError
	require.ErrorAs(t, err, &certErr, "URL-only sources must also verify TLS by default")
}

type tlsRegistryService struct {
	header   *types.Header
	builders hexutil.Bytes
	capacity hexutil.Bytes
}

func (s *tlsRegistryService) GetBlockByNumber(rpc.BlockNumber, bool) *types.Header {
	return s.header
}

func (s *tlsRegistryService) Call(args map[string]json.RawMessage, _ rpc.BlockNumberOrHash) (hexutil.Bytes, error) {
	data := args["input"]
	if len(data) == 0 {
		data = args["data"]
	}
	var input hexutil.Bytes
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, err
	}
	switch {
	case bytes.Equal(input, registryABI.Methods["getBuilders"].ID):
		return s.builders, nil
	case bytes.Equal(input, registryABI.Methods["defaultMaxKeys"].ID):
		return s.capacity, nil
	default:
		return nil, fmt.Errorf("unexpected registry call: %x", input)
	}
}

type tlsBidService struct{}

func (*tlsBidService) SendBid(buildertypes.BidArgs) common.Hash {
	return common.HexToHash("0x1234")
}
