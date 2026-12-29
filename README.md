# BSC-MEV-Sentry

BSC-MEV-Sentry serves as the proxy service for BSC MEV architecture, It has the following features:

1. Forward RPC requests: mev_sendBid, mev_params, mev_running to validators.
2. Forward `mev_reportIssue` from validators to builders.
3. Pay builders on behalf of validators for their bids.
4. Monitor validators' status and health.

See also: https://github.com/bnb-chain/BEPs/pull/322

For the details of mev_params, here are some notices:

1. The builder can call mev_params to obtain the delayLeftOver and bidSimulationLeftOver time settings, and then call
   the [BidBetterBefore](https://github.com/bnb-chain/bsc/blob/master/common/bidutil/bidutil.go) to calculate the
   deadline for sending the bid.
2. The builder can call mev_params to obtain the gasCeil of the validator, to generate a valid header in the block
   building settlement.
3. The builder can call mev_params to obtain the builderFeeCeil of the validator, to help to decide the builder fee.

# Usage

1. `make build`
2. Configure the [on-chain builder registry](#on-chain-builder-registry).
3. `.build/sentry -config ./configs/config.toml`

❗❗❗This is an important security notice: Please do not configure any validator's private key here. 
Please create entirely new accounts as pay bid accounts.

[Example configuration](configs/config-example.toml)

```toml
[Service]
HTTPListenAddr = "localhost:8555" # The address to listen on for HTTP requests.
ReportIssueListenAddr = "" # Empty uses HTTPListenAddr. Set a private address to isolate issue reporting.
GRPCListenAddr = "" # Optional BidBlock gRPC endpoint. Empty = disabled.
RPCConcurrency = 100 # Maximum concurrent requests per HTTP RPC listener.
GRPCConcurrency = 16 # Maximum concurrent gRPC BidBlock requests.
RPCTimeout = "10s" # Total RPC timeout. gRPC uses 10s when omitted.

[[Validators]] # A list of validators to forward requests to.
PrivateURL = "https://bsc-fuji" # The private rpc url of the validator, it can only been accessed in the local network.
SkipTLSVerify = false # Applies to bid forwarding and registry reads for this validator only.
PublicHostName = "bsc-fuji" # The domain name of the validator, if a request's HOST info is same with this, it will be forwarded to the validator.
PayAccountMode = "privateKey" # The unlock mode of the pay bid account.
PrivateKey = "..." # The private key of the pay bid account.

[[Validators]]
PrivateURL = "https://bsc-mathwallet"
PublicHostName = "bsc-mathwallet"
PayAccountMode = "keystore"
KeystorePath = "./keystore" # The keystore file path of the pay bid account.
PasswordFilePath = "./password.txt" # The path of the pay bid account's password file.
PayAccountAddress = "0x12c86Bf9...845B98F23" # The address of the pay bid account.

[[Validators]]
PrivateURL = "https://bsc-trustwallet"
PublicHostName = "bsc-trustwallet"
PayAccountMode = "privateKey" # The unlock mode of the pay account.
PrivateKey = "..." # The private key of the pay account.

# Registry synchronization ignores these static builder entries.
[[Builders]]
Address = "0x45EbEBe8...664D59c12" # The address of the builder.
URL = "http://bsc-builder-1" # The public URL of the builder.

[[Builders]]
Address = "0x980A75eC...fc9b863D5"
URL = "http://bsc-builder-2"

```

Validator HTTPS connections verify certificates and hostnames by default. `SkipTLSVerify = true` permits a trusted self-signed endpoint for that validator's bid forwarding and registry reads. Each validator has its own HTTP transport; builder issue-reporting connections always verify certificates.

By default, `mev_reportIssue` remains available on `HTTPListenAddr`. Set `ReportIssueListenAddr` to serve it exclusively on a loopback or private address reachable only by trusted validators. For a validator on the same host, use `127.0.0.1:8556` and set its `SentryURL` to `http://127.0.0.1:8556`.

Each JSON-RPC batch can contain up to 100 calls.

# On-chain builder registry

Registry sync is enabled by default. On BSC mainnet, you can omit the entire `[Registry]` section.
On testnet or other networks, set `ContractAddress` to the BuilderKeyRegistry proxy for that network.

```toml
[Registry]
Enabled = true
# ContractAddress = "0xeE66031cD2E7E2c22C7beA0C67f5C2504e6CDe4b" # BSC mainnet default
PollInterval = "10m" # Minimum 10 seconds.
```
