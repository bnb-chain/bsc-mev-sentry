package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSendBidRequiresRawBid(t *testing.T) {
	sentry := NewMevSentry(&Config{}, nil, nil)
	_, err := sentry.SendBid(t.Context(), BidArgsWrapper{})
	require.ErrorContains(t, err, "rawBid should not be nil")
}
