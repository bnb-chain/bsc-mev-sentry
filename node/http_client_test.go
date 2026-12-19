package node

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum/common"
	buildertypes "github.com/ethereum/go-ethereum/core/types/builder"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rpc"
)

func TestValidatorHTTPClientVerifiesTLSByDefault(t *testing.T) {
	transport := NewValidatorHTTPClient(false).Transport.(*http.Transport)

	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("validator HTTP client must verify TLS certificates by default")
	}
}

func TestValidatorHTTPClientAllowsExplicitTLSOptOut(t *testing.T) {
	transport := NewValidatorHTTPClient(true).Transport.(*http.Transport)

	if transport.TLSClientConfig == nil || !transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("explicit TLS verification opt-out was not applied")
	}
}

func TestValidatorSendBidTLS(t *testing.T) {
	rpcServer := rpc.NewServer()
	require.NoError(t, rpcServer.RegisterName("mev", &tlsBidService{}))
	server := httptest.NewTLSServer(rpcServer)
	defer server.Close()
	defer rpcServer.Stop()

	for _, tc := range []struct {
		name string
		skip bool
	}{
		{name: "verify by default"},
		{name: "explicit opt-out", skip: true},
		{name: "another validator still verifies"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := crypto.GenerateKey()
			require.NoError(t, err)
			v := NewValidator(ValidatorConfig{
				PrivateURL: server.URL, SkipTLSVerify: tc.skip,
				PayAccountMode: "privateKey", PrivateKey: hex.EncodeToString(crypto.FromECDSA(key)),
			}).(*validator)
			defer v.scheduler.Stop()
			defer v.client.Close()

			hash, err := v.SendBid(context.Background(), buildertypes.BidArgs{
				RawBid: &buildertypes.RawBid{GasFee: big.NewInt(0), BuilderFee: big.NewInt(0)},
			}, common.Address{})
			if tc.skip {
				require.NoError(t, err)
				require.Equal(t, common.HexToHash("0x1234"), hash)
			} else {
				var certErr x509.UnknownAuthorityError
				require.ErrorAs(t, err, &certErr)
			}
		})
	}
}

func TestBuilderReportIssueVerifiesTLS(t *testing.T) {
	rpcServer := rpc.NewServer()
	require.NoError(t, rpcServer.RegisterName("mev", &tlsBidService{}))
	server := httptest.NewTLSServer(rpcServer)
	defer server.Close()
	defer rpcServer.Stop()

	b := NewBuilder(BuilderConfig{URL: server.URL}).(*builder)
	err := b.ReportIssue(context.Background(), buildertypes.BidIssue{})
	var certErr x509.UnknownAuthorityError
	require.ErrorAs(t, err, &certErr)
}

type tlsBidService struct{}

func (*tlsBidService) SendBid(buildertypes.BidArgs) common.Hash {
	return common.HexToHash("0x1234")
}

func (*tlsBidService) ReportIssue(buildertypes.BidIssue) error { return nil }
