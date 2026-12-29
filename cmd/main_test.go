package main

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum/common"
	buildertypes "github.com/ethereum/go-ethereum/core/types/builder"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/bnb-chain/bsc-mev-sentry/node"
	"github.com/bnb-chain/bsc-mev-sentry/service"
)

type issueRecorder struct {
	reports []buildertypes.BidIssue
}

func (r *issueRecorder) ReportIssue(_ context.Context, issue buildertypes.BidIssue) error {
	r.reports = append(r.reports, issue)
	return nil
}

func TestMevReportIssueUsesConfiguredListener(t *testing.T) {
	issue := buildertypes.BidIssue{
		Builder: common.Address{1},
		Message: "simulation failed",
	}
	recorder := new(issueRecorder)
	sentry := service.NewMevSentry(&service.Config{}, nil, map[common.Address]node.Builder{
		issue.Builder: recorder,
	})

	t.Run("legacy listener", func(t *testing.T) {
		mevRPC, reportRPC := newMevRPCServers(sentry, "")
		t.Cleanup(mevRPC.Stop)
		require.Nil(t, reportRPC)

		client := rpc.DialInProc(mevRPC)
		t.Cleanup(client.Close)
		require.NoError(t, client.CallContext(t.Context(), nil, "mev_reportIssue", issue))
		require.Equal(t, []buildertypes.BidIssue{issue}, recorder.reports)
	})

	recorder.reports = nil
	publicRPC, reportRPC := newMevRPCServers(sentry, "127.0.0.1:8556")
	t.Cleanup(publicRPC.Stop)
	require.NotNil(t, reportRPC)
	t.Cleanup(reportRPC.Stop)
	publicClient := rpc.DialInProc(publicRPC)
	t.Cleanup(publicClient.Close)

	var rpcErr rpc.Error
	err := publicClient.CallContext(t.Context(), nil, "mev_reportIssue", issue)
	require.ErrorAs(t, err, &rpcErr)
	require.Equal(t, -32601, rpcErr.ErrorCode())
	require.Empty(t, recorder.reports)

	reportClient := rpc.DialInProc(reportRPC)
	t.Cleanup(reportClient.Close)

	require.NoError(t, reportClient.CallContext(t.Context(), nil, "mev_reportIssue", issue))
	require.Equal(t, []buildertypes.BidIssue{issue}, recorder.reports)
}

func TestMevRPCBatchItemLimit(t *testing.T) {
	server := newMevRPC(service.NewMevSentry(&service.Config{}, nil, nil))
	t.Cleanup(server.Stop)
	httpServer := httptest.NewServer(newMevHTTPHandler(server, 1))
	t.Cleanup(httpServer.Close)
	client, err := rpc.DialHTTP(httpServer.URL)
	require.NoError(t, err)
	t.Cleanup(client.Close)

	batch := make([]rpc.BatchElem, maxRPCBatchItems+1)
	for i := range batch {
		batch[i] = rpc.BatchElem{Method: "rpc_modules", Result: new(map[string]string)}
	}

	require.NoError(t, client.BatchCallContext(t.Context(), batch[:maxRPCBatchItems]))
	for _, elem := range batch[:maxRPCBatchItems] {
		require.NoError(t, elem.Error)
	}

	require.NoError(t, client.BatchCallContext(t.Context(), batch))
	var rpcErr rpc.Error
	require.ErrorAs(t, batch[0].Error, &rpcErr)
	require.Equal(t, -32600, rpcErr.ErrorCode())
	require.ErrorIs(t, batch[1].Error, rpc.ErrMissingBatchResponse)
}
