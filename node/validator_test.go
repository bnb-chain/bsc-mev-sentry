package node

import (
	"bytes"
	"context"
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

func TestRPCErrorClassOmitsUpstreamMessages(t *testing.T) {
	err := &url.Error{Op: "Post", URL: "https://rpc.example/secret", Err: context.DeadlineExceeded}
	require.Equal(t, "timeout", RPCErrorClass(err))
	require.Equal(t, "Unavailable", RPCErrorClass(status.Error(codes.Unavailable, err.Error())))
}
