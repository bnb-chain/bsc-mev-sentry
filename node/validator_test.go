package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/bnb-chain/bsc-mev-sentry/log"
)

func TestValidatorDialLogsOnlyPublicHost(t *testing.T) {
	var out bytes.Buffer
	log.SetWriter(log.AddSync(&out))
	defer log.SetWriter(log.AddSync(os.Stderr))

	// Invalid escaping fails during URL parsing without a network request.
	v := NewValidator(ValidatorConfig{
		PublicHostName: "validator.example",
		PrivateURL:     "https://user:password@private.example/key%zz?token=secret",
	})
	require.Nil(t, v)
	require.Contains(t, out.String(), "validator.example")
	for _, value := range []string{"password", "private.example", "key%zz", "secret"} {
		require.NotContains(t, out.String(), value)
	}
}

func TestRedactRPCError(t *testing.T) {
	for _, msg := range []string{"insufficient balance", "401 Unauthorized", "dial tcp 127.0.0.1:8545: connection refused"} {
		require.Equal(t, msg, RedactRPCError(errors.New(msg)))
	}

	const endpoint = "https://user:password@rpc.example:8545/v1/key?token=secret#fragment"
	err := &url.Error{Op: "Post", URL: endpoint, Err: context.DeadlineExceeded}
	require.Equal(t, `Post "https://rpc.example": context deadline exceeded`, RedactRPCError(err))
	require.Equal(t, endpoint, err.URL)

	grpcErr := status.Error(codes.Unavailable, "dial "+endpoint+": connection refused")
	require.Equal(t, "rpc error: code = Unavailable desc = dial https://rpc.example: connection refused", RedactRPCError(grpcErr))

	wrapped := fmt.Errorf("registry: read %s: %w", endpoint, errors.New("retry wss://[::1]:8546/key failed"))
	require.Equal(t, "registry: read https://rpc.example: retry wss://[::1] failed", RedactRPCError(wrapped))
}
