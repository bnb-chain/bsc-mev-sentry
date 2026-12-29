package middlewares

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/bnb-chain/bsc-mev-sentry/log"
)

func TestPanicRecoveryOmitsRequestSecrets(t *testing.T) {
	var out bytes.Buffer
	log.SetWriter(log.AddSync(&out))
	defer log.SetWriter(log.AddSync(os.Stderr))

	router := gin.New()
	router.Use(PanicRecovery())
	router.POST("/rpc/:key", func(*gin.Context) { panic(errors.New("handler failed")) })
	req := httptest.NewRequest(http.MethodPost, "/rpc/path-secret?token=query-secret", nil)
	req.Header.Set("Cookie", "session=cookie-secret")
	req.Header.Set("Authorization", "Bearer auth-secret")
	req.Header.Set("X-API-Key", "header-secret")
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	require.Equal(t, http.StatusInternalServerError, resp.Code)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &entry))
	require.Equal(t, "handler failed", entry["err"])
	require.NotEmpty(t, entry["stack"])
	require.NotContains(t, out.String(), "-secret")
}
