package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ethereum/go-ethereum/common"

	"github.com/bnb-chain/bsc-mev-sentry/node"
)

func TestBuilderSet_ConcurrentReadersDuringReplace(t *testing.T) {
	addr := common.HexToAddress("0xaa")
	original := []node.BuilderConfig{{Address: addr}}
	expanded := []node.BuilderConfig{{Address: addr}, {Address: common.HexToAddress("0xbb")}}
	set := NewBuilderSet(nil)
	set.Replace(original)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			set.Replace(expanded)
			set.Replace(original)
		}
	}()
	for i := 0; i < 100; i++ {
		require.True(t, set.Allowed(addr), "a key in both snapshots must stay admitted")
	}
	<-done
}

func TestNewMevSentry_StaticPathStillWorks(t *testing.T) {
	addr := common.HexToAddress("0x1")
	s := NewMevSentry(&Config{}, nil, map[common.Address]node.Builder{addr: nil})
	has, err := s.HasBuilder(context.Background(), addr)
	require.NoError(t, err)
	require.True(t, has)
	has, err = s.HasBuilder(context.Background(), common.HexToAddress("0x2"))
	require.NoError(t, err)
	require.False(t, has)
	require.False(t, s.RegistryStatus().Enabled)
	require.Equal(t, 1, s.RegistryStatus().BuilderCount)
}
