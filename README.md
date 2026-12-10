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
2. `.build/sentry -config ./configs/config.toml`

❗❗❗This is an important security notice: Please do not configure any validator's private key here. 
Please create entirely new accounts as pay bid accounts.

config-example.toml:
```
[Service]
HTTPListenAddr = "localhost:8555" # The address to listen on for HTTP requests.
ReportIssueListenAddr = "" # Empty uses HTTPListenAddr. Set a private address to isolate issue reporting.
GRPCListenAddr = "" # Optional BidBlock gRPC endpoint. Empty = disabled.
RPCConcurrency = 100 # Maximum concurrent requests per HTTP RPC listener.
GRPCConcurrency = 16 # Maximum concurrent gRPC BidBlock requests.
RPCTimeout = "10s" # Total RPC timeout. gRPC uses 10s when omitted.

[[Validators]] # A list of validators to forward requests to.
PrivateURL = "https://bsc-fuji" # The private rpc url of the validator, it can only been accessed in the local network.
PublicHostName = "bsc-fuji" # The domain name of the validator, if a request's HOST info is same with this, it will be forwarded to the validator.
PayAccountMode = "privateKey" # The unlock mode of the pay bid account.
PrivateKey = "59ba8068eb256d520...2bd306e1bd603fdb8c8da10e8" # The private key of the pay bid account.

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
PrivateKey = "59ba8068eb...d306e1bd603fdb8c8da10e8" # The private key of the pay account.

[Registry]
Enabled = false # Use the static builder list below.

[[Builders]]
Address = "0x45EbEBe8...664D59c12" # The address of the builder.
URL = "http://bsc-builder-1" # The public URL of the builder.

[[Builders]]
Address = "0x980A75eC...fc9b863D5"
URL = "http://bsc-builder-2"

```

By default, `mev_reportIssue` remains available on `HTTPListenAddr`. Set `ReportIssueListenAddr` to serve it exclusively on a loopback or private address reachable only by trusted validators. For a validator on the same host, use `127.0.0.1:8556` and set its `SentryURL` to `http://127.0.0.1:8556`.

Each JSON-RPC batch can contain up to 100 calls.

# On-chain builder registry

By default, the sentry synchronizes its allowlist from the Good Will Alliance BuilderKeyRegistry.
Set `Registry.ContractAddress` to the registry proxy on your network and configure at least one
`Validators.PrivateURL`. When upgrading a deployment that uses static `[[Builders]]`, set
`Enabled = false` under `[Registry]` to keep using that list.

```toml
[Registry]
Enabled = true
ContractAddress = "0x..."            # registry proxy address on this network
PollInterval = "10m"

[[Registry.ExtraBuilders]]           # always accepted in addition to the registry set
Address = "0x..."
URL = "http://my-builder"
```

Behavior:

- Each poll tries the distinct `Validators.PrivateURL` endpoints in configuration order.
  All sources must be trusted nodes on the same chain.
  A dial, read, or decode failure advances to the next source; the first successful snapshot wins.
  Each source gets up to 10 seconds for the complete attempt, so a poll can take up to 10 seconds
  per distinct source when nodes time out. Shutdown cancels the current attempt and stops retries.
- Both the finalized header and contract state are read from the same source.
- At the same finalized block hash, `defaultMaxKeys()` must return a nonzero value.
  This rejects the uninitialized implementation address (`not_a_registry`) without
  rejecting an initialized proxy whose builder list is empty. The check is not proof
  of contract identity; operators must still verify the deployed proxy address.
- The static `[[Builders]]` list is ignored. The HTTP and gRPC service ports open only after the
  first non-empty on-chain read; until then the sentry keeps retrying, and SIGINT/SIGTERM still shut it down.
- Effective allowlist = registry set ∪ `ExtraBuilders`.
- Reads take `getBuilders()` at the finalized block, so an applied change is never rolled back by a
  reorg. If the set changed it is swapped in atomically; requests never see a half-updated allowlist.
- Poll schedule: every `PollInterval` (default 10 minutes, minimum 10 seconds) after startup; every
  3 seconds when waiting for the first non-empty list; after a failed read, including the first one, retry from 2 seconds
  with exponential backoff up to 1 minute. Positive `PollInterval` values below 10 seconds produce a startup warning and use 10 seconds.
- If all sources fail, the current allowlist stays in place and a warning is logged.
  An address returning no data fails with `no_code_at_address`; an invalid or zero
  `defaultMaxKeys()` result fails with `not_a_registry`. Neither changes the current state
  or allows the service ports to open before a non-empty first read.
- At startup, an empty on-chain list yields `result="empty"` and keeps service ports closed, even with
  `ExtraBuilders`. After startup, a valid empty list removes all registry-derived keys and report URLs.
  Only local `ExtraBuilders` remain eligible; with none configured, all bids are rejected.
- `mev_hasBuilder` answers from the sentry allowlist rather than from the validator node.
- A builder whose issue-reporting URL cannot be dialed is still allowlisted; the connection is retried
  on the next `mev_reportIssue`.

Observability:

- `mev_registryStatus` (read-only RPC) returns the source (`static` or `registry`), the block number,
  block hash, fetch time and fingerprint of the applied snapshot, the effective builder count, and the
  class of the last sync issue (`empty_registry`, `eth_call_failed`, `resolve_block_failed`, `no_code_at_address`,
  `decode_failed`, `not_a_registry`, `timeout`, `fetch_failed`). The full error, which may contain the
  node URL, is only written to the sentry log. Two sentries reporting the same fingerprint hold the same set.
- Prometheus: `bsc_mev_sentry_registry_sync_total{result}`, `bsc_mev_sentry_registry_synced_block`,
  `bsc_mev_sentry_registry_builder_count`, `bsc_mev_sentry_registry_last_success_timestamp_seconds`.
