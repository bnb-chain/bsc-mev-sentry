package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"

	"github.com/bnb-chain/bsc-mev-sentry/node"
)

func TestSendBidRequiresRawBid(t *testing.T) {
	sentry := NewMevSentry(&Config{}, nil, nil)
	_, err := sentry.SendBid(t.Context(), BidArgsWrapper{})
	require.ErrorContains(t, err, "rawBid should not be nil")
}

type permissionValidator struct {
	mockValidator
	requests []common.Address
	result   *ethclient.BidBlockPermission
}

func (v *permissionValidator) GetBidBlockPermission(_ context.Context, builder common.Address) (*ethclient.BidBlockPermission, error) {
	v.requests = append(v.requests, builder)
	return v.result, nil
}

func TestGetBidBlockPermissionChecksSentryAllowlist(t *testing.T) {
	const validatorHost = "validator"
	registered, unregistered := common.Address{1}, common.Address{2}
	validator := &permissionValidator{result: &ethclient.BidBlockPermission{Reason: "manual"}}
	builders := NewBuilderSet(map[common.Address]node.Builder{registered: nil})
	state := NewRegistryState(true, common.Address{}, builders.Len())
	sentry := NewMevSentryWithSet(&Config{},
		map[string]node.Validator{validatorHost: validator},
		builders, state,
	)
	denied := &ethclient.BidBlockPermission{Allowed: false, Reason: "builder_not_registered"}

	result, err := sentry.GetBidBlockPermission(t.Context(), GetBidBlockPermissionArgs{
		Builder: unregistered, ValidatorHostName: validatorHost,
	})
	require.NoError(t, err)
	require.Equal(t, denied, result)
	require.Empty(t, validator.requests)

	result, err = sentry.GetBidBlockPermission(t.Context(), GetBidBlockPermissionArgs{
		Builder: registered, ValidatorHostName: validatorHost,
	})
	require.NoError(t, err)
	require.Same(t, validator.result, result)
	require.Equal(t, []common.Address{registered}, validator.requests)

	builders.Replace(nil)
	result, err = sentry.GetBidBlockPermission(t.Context(), GetBidBlockPermissionArgs{
		Builder: registered, ValidatorHostName: validatorHost,
	})
	require.NoError(t, err)
	require.Equal(t, denied, result)
	require.Equal(t, []common.Address{registered}, validator.requests)
}
