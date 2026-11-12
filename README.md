## X1 EcoChain

X1 EcoChain is an energy-efficient, EVM-compatible Layer-1 blockchain that runs
on a global network of low-power physical nodes (**X1Nodes**). Each X1Node draws
only about **3 Wh**, and anyone can join the network by running one at home. The
network does not depend on centralized data centers.

Because X1 EcoChain is fully compatible with the Ethereum Virtual Machine (EVM),
you can deploy existing Ethereum smart contracts and dApps without rewriting
them. Transactions cost less, and the network can process more operations.

This repository holds the X1 EcoChain node client. It is built on
[go-ethereum](https://github.com/ethereum/go-ethereum), so much of its tooling,
many of its binaries and most of its docs follow Ethereum conventions, such as
the binary name `geth`.

[![API Reference](https://pkg.go.dev/badge/github.com/ethereum/go-ethereum)](https://pkg.go.dev/github.com/ethereum/go-ethereum?tab=doc)
[![Discord](https://img.shields.io/badge/discord-join%20chat-blue.svg)](https://discord.gg/x1ecochain)

## Key features

- **Proof of Nodes (PoN) consensus**: a global network of X1Nodes keeps blocks
  intact, supports validators, signs blocks and keeps the network available. It
  does this without the computational cost of Proof of Work and resists 51% and
  Sybil attacks.
- **Fast and cheap**: blocks confirm in about **7.5 seconds**, the network
  handles up to **~2,000 TPS**, and gas costs about **$0.01 per transaction**.
- **EVM-compatible**: works with existing Ethereum tooling and supports the
  **ECO-20** token standard, which is EVM-compatible.
- **Built-in ecosystem tools**: a cross-chain bridge, a token constructor, and
  JS and Python SDKs.
- **Low energy and hardware cost**: an X1Node is fanless, nearly silent and
  draws about 3 Wh.

## Consensus: Proof of Nodes

In PoN, validators take turns proposing and validating blocks in a fixed,
deterministic rotation. No one solves cryptographic puzzles. Only credentialed
participants who meet the requirements for validator status can validate, which
gives the network fast finality and high throughput.

### Finality model

X1 EcoChain combines two kinds of finality:

- **Economic finality (fast finality)**: validators vote on blocks using BFT.
  Once a supermajority of validators confirms a block, the block is irreversible.
  Slashing penalizes misbehaving validators.
- **Probabilistic finality**: a fallback in which a block becomes final once
  enough blocks have been built on top of it.

To run a node as a mini-validator, use the `--minivalidator` flag (see
`geth --help` for related `minivalidator.*` options).

## Native Token

**X1 Coin ($X1)** is the native token of X1 EcoChain. It works the way ETH does
on Ethereum. It is used to:

1. pay `gas` to deploy or call smart contracts
2. stake for validator status

The planned emission is **1,000,000,000 $X1**. On the testnet, the native coin
is **X1T**.

## Networks

### Maculatus Testnet

| Parameter | Value                                                                |
| --------- | -------------------------------------------------------------------- |
| Network   | Maculatus Testnet                                                    |
| Chain ID  | `10778`                                                              |
| RPC       | [https://maculatus-rpc.x1eco.com/](https://maculatus-rpc.x1eco.com/) |
| Coin      | `X1T`                                                                |
| Explorer  | [https://maculatus-scan.x1eco.com/](https://maculatus-scan.x1eco.com/) |

**Faucet**: join the [X1 EcoChain Discord](https://discord.gg/x1ecochain), go to
`#faucet` and send `/faucet <your_wallet_address>`. You will receive 100 X1T.
You can claim once every 24 hours, and only while your balance is below 500 X1T.

## Building the source

Many of the steps below are the same as or similar to go-ethereum.

For prerequisites and detailed build instructions, see the go-ethereum
[Installation Instructions](https://geth.ethereum.org/docs/getting-started/installing-geth).

To build `geth`, you need Go (version 1.24 or later) and a C compiler (GCC 5 or
later). Install them with your package manager, then run:

```shell
make geth
```

or, to build the full suite of utilities:

```shell
make all
```

If running a self-built binary gives this error:

```shell
Caught SIGILL in blst_cgo_init, consult <blst>/bindinds/go/README.md.
```

set these environment variables and build again:

```shell
export CGO_CFLAGS="-O -D__BLST_PORTABLE__"
export CGO_CFLAGS_ALLOW="-O -D__BLST_PORTABLE__"
```

## Executables

The project includes several wrappers and executables in the `cmd` directory.

|  Command   | Description                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| :--------: | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **`geth`** | The main X1 EcoChain client binary and the entry point into the X1 EcoChain network (main-, test- or private net). It can run as a full node (default) or an archive node (keeping all historical state). It offers the same RPC and other interfaces as go-ethereum, plus more, so other processes can use it as a gateway into the network through JSON-RPC endpoints over HTTP, WebSocket and/or IPC. For command-line options, run `geth --help` or see the [CLI page](https://geth.ethereum.org/docs/interface/command-line-options). |
|   `clef`   | A stand-alone signing tool that can act as a backend signer for `geth`.                                                                                                                                                                                                                                                                                                                                                                                                              |
|  `devp2p`  | Utilities for interacting with nodes on the networking layer without running a full blockchain.                                                                                                                                                                                                                                                                                                                                                                                             |
|  `abigen`  | A source code generator that turns Ethereum contract definitions into easy-to-use, compile-time type-safe Go packages. It works on plain [Ethereum contract ABIs](https://docs.soliditylang.org/en/develop/abi-spec.html) and offers more features when the contract bytecode is also available. It also accepts Solidity source files, which makes development much simpler. See the [Native DApps](https://geth.ethereum.org/docs/dapp/native-bindings) page for details.                        |
| `bootnode` | A stripped-down client that only takes part in the network node discovery protocol and runs none of the higher-level application protocols. It can serve as a lightweight bootstrap node that helps nodes find peers in private networks.                                                                                                                                                                                                                     |
|   `evm`    | A developer version of the EVM (Ethereum Virtual Machine) that runs bytecode snippets in a configurable environment and execution mode. Use it for isolated, fine-grained debugging of EVM opcodes (e.g. `evm --code 60ff60ff --debug run`).                                                                                                                                                                                                                     |
| `rlpdump`  | A developer tool that converts binary RLP ([Recursive Length Prefix](https://ethereum.org/en/developers/docs/data-structures-and-encoding/rlp)) dumps into a readable hierarchy (e.g. `rlpdump --hex CE0183FFFFFFC4C304050583616263`). RLP is the data encoding the Ethereum protocol uses for both networking and consensus.                                                                                                                                                                                      |

## Running `geth`

Covering every command-line flag is out of scope here (see the
[CLI Wiki page](https://geth.ethereum.org/docs/fundamentals/command-line-options)),
but here are a few common setups to get your own `geth` instance running
quickly.

### Steps to Run a Full Node

#### 1. Build the binary

```shell
make geth
```

The binary is written to `./build/bin/geth`.

#### 2. Get the network config files

Get the `genesis.json` and `config.toml` for the network you want to join (for
example, the Maculatus testnet) from the X1 EcoChain team or
[Discord](https://discord.gg/x1ecochain).

#### 3. Initialize the data directory

```shell
./geth --datadir ./node init ./genesis.json
```

#### 4. Start a full node

```shell
./geth --config ./config.toml --datadir ./node --cache 8000 --rpc.allow-unprotected-txs --history.transactions 0
```

For higher performance, if state consistency matters less to you, run the
full node with `--tries-verify-mode none`:

```shell
./geth --config ./config.toml --datadir ./node --cache 8000 --rpc.allow-unprotected-txs --history.transactions 0 --tries-verify-mode none
```

#### 5. Monitor node status

By default, the node writes its log to the file set in `config.toml`, under
`./node`. Once the node starts syncing, the log shows lines like this:

```shell
lvl=info msg="Imported new chain segment" blocks=1 txs=177 mgas=17.317 elapsed=31.131ms mgasps=556.259 number=21,153,429 hash=0x42e6...d8db dirty="0.00 B"
```

#### 6. Interact with the full node

Run `geth`'s built-in interactive
[JavaScript console](https://geth.ethereum.org/docs/interface/javascript-console)
with the trailing `console` subcommand. In the console you can use
[`web3` methods](https://web3js.readthedocs.io/en/) (note: the `web3` version
bundled with `geth` is very old and does not match the current docs) and
`geth`'s own [management APIs](https://geth.ethereum.org/docs/rpc/server). The
console is optional. You can always attach to a running `geth` instance with
`geth attach`.

_Note: Some built-in protections stop transactions from crossing between
mainnet and testnet, but you should still keep separate accounts for testing
and for real funds. Unless you move accounts yourself, `geth` keeps the two
networks separate and does not share accounts between them._

### Configuration

Instead of passing many flags to the `geth` binary, you can pass a
configuration file:

```shell
$ geth --config /path/to/your_config.toml
```

To see what the file should look like, use the `dumpconfig` subcommand to
export your current configuration:

```shell
$ geth --your-favourite-flags dumpconfig
```

### Programmatically interfacing `geth` nodes

As a developer, you will soon want to interact with `geth` and the X1 EcoChain
network from your own programs rather than through the console. For this,
`geth` has built-in support for JSON-RPC APIs
([standard APIs](https://ethereum.github.io/execution-apis/api-documentation/)
and
[`geth`-specific APIs](https://geth.ethereum.org/docs/interacting-with-geth/rpc)).
These are available over HTTP, WebSockets and IPC (UNIX sockets on UNIX
platforms, named pipes on Windows).

The IPC interface is on by default and exposes every API `geth` supports. The
HTTP and WS interfaces must be turned on manually and, for security, expose only
a subset of the APIs. You can turn each one on or off and configure it as you
would expect.

HTTP-based JSON-RPC API options:

- `--http` Enable the HTTP-RPC server
- `--http.addr` HTTP-RPC server listening interface (default: `localhost`)
- `--http.port` HTTP-RPC server listening port (default: `8545`)
- `--http.api` APIs offered over the HTTP-RPC interface (default:
  `eth,net,web3`)
- `--http.corsdomain` Comma-separated list of domains to accept cross-origin
  requests from (enforced by the browser)
- `--ws` Enable the WS-RPC server
- `--ws.addr` WS-RPC server listening interface (default: `localhost`)
- `--ws.port` WS-RPC server listening port (default: `8546`)
- `--ws.api` APIs offered over the WS-RPC interface (default: `eth,net,web3`)
- `--ws.origins` Origins to accept WebSocket requests from
- `--ipcdisable` Disable the IPC-RPC server
- `--ipcpath` Filename for the IPC socket/pipe within the datadir (explicit
  paths escape it)

To connect to a `geth` node configured with these flags over HTTP, WS or IPC,
use the libraries and tools of your own programming environment. All transports
use [JSON-RPC](https://www.jsonrpc.org/specification), and you can reuse one
connection for many requests.

**Note: Understand the security risks before you open an HTTP/WS transport!
Attackers on the internet actively try to break into nodes with exposed APIs.
Also, any browser tab can reach web servers running locally, so a malicious web
page could try to break into APIs available on your machine!**

## Running a bootnode

Bootnodes are very lightweight nodes that are not behind a NAT and run only the
discovery protocol. When you start a node, it logs its enode, a public
identifier that other nodes can use to connect to it.

First, the bootnode needs a key. This command creates one and saves it to
`boot.key`:

```
bootnode -genkey boot.key
```

Then start the bootnode with that key:

```
bootnode -nodekey boot.key -addr :30311
```

You can pass any port to `-addr`. When the bootnode is running, it prints its
enode URL and node record to the terminal:

```
enode://3063d1c9e1b8...2da48a96@127.0.0.1:0?discport=30311
Note: you're using cmd/bootnode, a developer tool.
We recommend using a regular node as bootstrap node for production deployments.
INFO [08-21|11:11:30.687] New local node record                    seq=1,692,616,290,684 id=2c9af1742f8f85ce ip=<nil> udp=0 tcp=0
```

## Contribution

Thank you for considering a contribution to the source code! We welcome
contributions from anyone on the internet and appreciate even the smallest
fixes!

To contribute to X1 EcoChain, fork the repository, make your fix, commit it and
send a pull request for the maintainers to review and merge. For more complex
changes, check with the core devs first on
[our Discord channel](https://discord.gg/x1ecochain). This makes sure your
changes fit the project's general direction and gets you early feedback, which
makes your work easier and our review and merge faster.

Please make sure your contributions follow our coding guidelines:

- Code must follow the official Go
  [formatting](https://golang.org/doc/effective_go.html#formatting) guidelines
  (i.e. use [gofmt](https://golang.org/cmd/gofmt/)).
- Code must be documented following the official Go
  [commentary](https://golang.org/doc/effective_go.html#commentary) guidelines.
- Pull requests must be based on and opened against the `master` branch.
- Commit messages should start with the package(s) they change.
  - E.g. "eth, rpc: make trace configs optional"

See the
[Developers' Guide](https://geth.ethereum.org/docs/developers/geth-developer/dev-guide)
for more on setting up your environment, managing project dependencies and
testing.

## License

The X1 EcoChain library (i.e. all code outside the `cmd` directory) is licensed
under the
[GNU Lesser General Public License v3.0](https://www.gnu.org/licenses/lgpl-3.0.en.html),
which is also included in this repository as the `COPYING.LESSER` file.

The X1 EcoChain binaries (i.e. all code inside the `cmd` directory) are licensed
under the
[GNU General Public License v3.0](https://www.gnu.org/licenses/gpl-3.0.en.html),
which is also included in this repository as the `COPYING` file.
