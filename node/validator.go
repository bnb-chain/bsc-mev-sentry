package node

import (
	"context"
	"crypto/tls"
	"errors"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	buildertypes "github.com/ethereum/go-ethereum/core/types/builder"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/bnb-chain/bsc-mev-sentry/account"
	"github.com/bnb-chain/bsc-mev-sentry/log"
	"github.com/bnb-chain/bsc-mev-sentry/metrics"
)

var (
	PayBidTxGasUsed = uint64(25000)

	dialer = &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 60 * time.Second,
	}

	transport = &http.Transport{
		DialContext:         dialer.DialContext,
		MaxIdleConnsPerHost: 50,
		MaxConnsPerHost:     50,
		IdleConnTimeout:     90 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
	}

	client = &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
	}
)

type Validator interface {
	SendBid(context.Context, buildertypes.BidArgs, common.Address) (common.Hash, error)
	SendBidBlock(ctx context.Context, args buildertypes.BidBlockArgs, builder common.Address, bidHash common.Hash) (common.Hash, error)
	// SendBidBlockRLP forwards over gRPC; it returns ErrGRPCNotConfigured without GRPCURL.
	SendBidBlockRLP(ctx context.Context, bidBlockRLP, signature []byte, builder common.Address, bidHash common.Hash) (common.Hash, error)
	GetBidBlockPermission(ctx context.Context, builder common.Address) (*ethclient.BidBlockPermission, error)
	MevRunning() bool
	HasBuilder(ctx context.Context, builder common.Address) (bool, error)
	MevParams(ctx context.Context) (*buildertypes.MevParams, error)
	BuilderFeeCeil() *big.Int
	GeneratePayBidTx(ctx context.Context, args buildertypes.BidArgs, builder common.Address, builderFee *big.Int) (hexutil.Bytes, error)
}

type ValidatorConfig struct {
	PrivateURL string
	// GRPCURL is the validator's BidBlockService address; empty rejects gRPC BidBlocks.
	GRPCURL        string
	PublicHostName string

	PayAccountMode account.Mode
	// PrivateKey private key of sentry wallet
	PrivateKey string
	// KeystorePath path of keystore
	KeystorePath string
	// PasswordFilePath stores keystore password
	PasswordFilePath string
	// PayAccountAddress public address of sentry wallet
	PayAccountAddress string
}

var rpcURLPattern = regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"<>]+`)

// RedactRPCError replaces URLs in log messages with the public name of the RPC peer.
func RedactRPCError(err error, name string) string {
	msg := err.Error()
	if !strings.Contains(msg, "://") {
		return msg
	}
	if name == "" || strings.Contains(name, "://") {
		name = "[redacted]"
	}
	return rpcURLPattern.ReplaceAllStringFunc(msg, func(raw string) string {
		// Keep separators in wrapped errors such as "dial https://host/key: failed".
		endpoint := strings.TrimRight(raw, ".,;:!?)'}")
		return name + raw[len(endpoint):]
	})
}

// DialValidatorRPC connects to a validator using the shared HTTP client.
func DialValidatorRPC(ctx context.Context, privateURL string) (*ethclient.Client, error) {
	return ethclient.DialOptions(ctx, privateURL, rpc.WithHTTPClient(client))
}

func NewValidator(config ValidatorConfig) Validator {
	cli, err := DialValidatorRPC(context.Background(), config.PrivateURL)
	if err != nil {
		log.Errorw("failed to dial validator", "validator", config.PublicHostName, "err", RedactRPCError(err, config.PublicHostName))
		return nil
	}

	var grpcClient *bidBlockGRPCClient
	if config.GRPCURL != "" {
		if grpcClient, err = newBidBlockGRPCClient(config.GRPCURL); err != nil {
			log.Errorw("failed to dial validator gRPC", "validator", config.PublicHostName, "err", RedactRPCError(err, config.PublicHostName))
			return nil
		}
	}

	acc, err := account.New(&account.Config{
		Mode:             config.PayAccountMode,
		PrivateKey:       config.PrivateKey,
		KeystorePath:     config.KeystorePath,
		PasswordFilePath: config.PasswordFilePath,
		Address:          config.PayAccountAddress})
	if err != nil {
		log.Panicw("failed to create payAccount", "err", err)
	}

	v := &validator{
		cfg:        config,
		client:     cli,
		grpc:       grpcClient,
		scheduler:  gocron.NewScheduler(time.UTC),
		payAccount: acc,
	}

	if _, err := v.scheduler.Every(10).Second().Do(func() {
		v.refresh()
	}); err != nil {
		log.Debugw("error while setting up scheduler", "err", err)
	}

	v.scheduler.StartAsync()

	return v
}

type validator struct {
	cfg        ValidatorConfig
	client     *ethclient.Client
	grpc       *bidBlockGRPCClient // nil without GRPCURL
	payAccount account.Account

	scheduler         *gocron.Scheduler
	chainID           atomic.Pointer[big.Int]
	mevRunning        uint32
	mevParams         atomic.Pointer[buildertypes.MevParams]
	payAccountBalance atomic.Pointer[big.Int]
}

func (n *validator) SendBid(ctx context.Context, args buildertypes.BidArgs, builder common.Address) (common.Hash, error) {
	start := time.Now()
	hash, err := n.client.SendBid(ctx, args)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to send bid", "err", RedactRPCError(err, n.cfg.PublicHostName))

		if strings.Contains(err.Error(), "timeout") {
			err = errors.New("timeout when send bid to validator")
		}
	}
	log.Debugw("[BID RESP]", "block", args.RawBid.BlockNumber, "builder", builder,
		"hash", args.RawBid.Hash().TerminalString(), "elapsedUs", time.Since(start).Microseconds())

	return hash, err
}

func (n *validator) SendBidBlock(ctx context.Context, args buildertypes.BidBlockArgs, builder common.Address, bidHash common.Hash) (common.Hash, error) {
	start := time.Now()
	hash, err := n.client.SendBidBlock(ctx, args)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to send bid block",
			"block", args.BidBlock.Header.Number,
			"builder", builder,
			"bidHash", bidHash.TerminalString(),
			"err", RedactRPCError(err, n.cfg.PublicHostName))

		if strings.Contains(err.Error(), "timeout") {
			err = errors.New("timeout when send bid block to validator")
		}
	}
	log.Debugw("[BID BLOCK RESP]", "block", args.BidBlock.Header.Number, "builder", builder,
		"bidHash", bidHash.TerminalString(), "elapsedUs", time.Since(start).Microseconds())

	return hash, err
}

func (n *validator) SendBidBlockRLP(ctx context.Context, bidBlockRLP, signature []byte, builder common.Address, bidHash common.Hash) (common.Hash, error) {
	if n.grpc == nil {
		return common.Hash{}, ErrGRPCNotConfigured
	}
	log.Debugw("[BID BLOCK GRPC FORWARD]", "validator", n.cfg.PublicHostName, "builder", builder,
		"bidHash", bidHash.TerminalString(), "payloadBytes", len(bidBlockRLP))
	start := time.Now()
	hash, err := n.grpc.SendBidBlock(ctx, bidBlockRLP, signature)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to send bid block over gRPC",
			"builder", builder,
			"bidHash", bidHash.TerminalString(),
			"err", RedactRPCError(err, n.cfg.PublicHostName))
		err = fromGRPCStatus(err)
	}
	log.Debugw("[BID BLOCK GRPC RESP]", "builder", builder, "bidHash", bidHash.TerminalString(),
		"payloadBytes", len(bidBlockRLP), "elapsedUs", time.Since(start).Microseconds())

	return hash, err
}

func (n *validator) GetBidBlockPermission(ctx context.Context, builder common.Address) (*ethclient.BidBlockPermission, error) {
	result, err := n.client.GetBidBlockPermission(ctx, builder)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to get bid block permission", "err", RedactRPCError(err, n.cfg.PublicHostName))

		if strings.Contains(err.Error(), "timeout") {
			err = errors.New("timeout when get bid block permission from validator")
		}
	}
	return result, err
}

func (n *validator) MevRunning() bool {
	return atomic.LoadUint32(&n.mevRunning) == 1
}

func (n *validator) HasBuilder(ctx context.Context, builder common.Address) (bool, error) {
	has, err := n.client.HasBuilder(ctx, builder)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to check if has builder", "err", RedactRPCError(err, n.cfg.PublicHostName))

		if strings.Contains(err.Error(), "timeout") {
			err = errors.New("timeout when check if has builder")
		}
	}

	return has, err
}

func (n *validator) refresh() {
	chainID, err := n.client.ChainID(context.Background())
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to fetch chainID", "validator", n.cfg.PublicHostName, "err", RedactRPCError(err, n.cfg.PublicHostName))
	}

	if chainID != nil {
		n.chainID.Store(chainID)
	}

	mevRunning, err := n.client.MevRunning(context.Background())
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to fetch mev running status", "validator", n.cfg.PublicHostName, "err", RedactRPCError(err, n.cfg.PublicHostName))
	}

	if mevRunning {
		atomic.StoreUint32(&n.mevRunning, 1)
	} else {
		atomic.StoreUint32(&n.mevRunning, 0)
	}

	balance, err := n.client.BalanceAt(context.Background(), n.payAccount.Address(), nil)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to fetch validator payAccount balance", "err", RedactRPCError(err, n.cfg.PublicHostName))
	}

	if balance != nil {
		n.payAccountBalance.Store(balance)
	}

	params, err := n.client.MevParams(context.Background())
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to fetch validator mev params", "err", RedactRPCError(err, n.cfg.PublicHostName))
	}

	if params != nil {
		n.mevParams.Store(params)
	}
}

func (n *validator) MevParams(_ context.Context) (*buildertypes.MevParams, error) {
	return n.mevParams.Load(), nil
}

func (n *validator) BuilderFeeCeil() *big.Int {
	params := n.mevParams.Load()
	if params != nil {
		return params.BuilderFeeCeil
	}

	log.Errorw("mev params is nil, return 0 for BuilderFeeCeil", "validator", n.cfg.PublicHostName)

	return big.NewInt(0)
}

func (n *validator) GeneratePayBidTx(_ context.Context, args buildertypes.BidArgs, builder common.Address, builderFee *big.Int) (hexutil.Bytes, error) {
	// take pay bid tx as block tag
	var amount = big.NewInt(0)

	if builderFee != nil {
		amount = builderFee
	}

	if n.payAccountBalance.Load().Cmp(amount) < 0 {
		metrics.AccountError.WithLabelValues(n.payAccount.Address().String(), "insufficient_balance").Inc()
		log.Errorw("insufficient balance", "balance", n.payAccountBalance.Load().String(),
			"builderFee", builderFee.String())
		return nil, errors.New("insufficient balance")
	}

	start := time.Now()
	nonce, err := n.client.NonceAt(context.Background(), n.payAccount.Address(), nil)
	if err != nil {
		metrics.ChainError.Inc()
		log.Errorw("failed to fetch validator payAccount nonce", "err", RedactRPCError(err, n.cfg.PublicHostName))
		return nil, err
	}
	log.Debugw("Get payAccount nonce", "block", args.RawBid.BlockNumber, "builder", builder, "hash", args.RawBid.Hash().TerminalString(), "elapsed", time.Since(start).Milliseconds())

	tx := types.NewTx(&types.LegacyTx{
		Nonce:    nonce,
		GasPrice: big.NewInt(0),
		Gas:      PayBidTxGasUsed,
		To:       &builder,
		Value:    amount,
	})

	signedTx, err := n.payAccount.SignTx(tx, n.chainID.Load())
	if err != nil {
		log.Errorw("failed to sign pay bid tx", "err", err)
		return nil, err
	}

	payBidTx, err := signedTx.MarshalBinary()
	if err != nil {
		log.Errorw("failed to marshal pay bid tx", "err", err)
		return nil, err
	}

	return payBidTx, nil
}
