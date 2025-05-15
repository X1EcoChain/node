package minivalidator

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/consensus"
	"github.com/ethereum/go-ethereum/consensus/parlia"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/stateless"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/event"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/minivalidator/minivalidatorconfig"
	"github.com/ethereum/go-ethereum/params"
	lru "github.com/hashicorp/golang-lru"
)

const (
	// resultQueueSize is the size of channel listening to sealing result.
	resultQueueSize = 10

	// chainHeadChanSize is the size of channel listening to ChainHeadEvent.
	chainHeadChanSize = 10

	// keep recently validated blocks to avoid double sign for safety
	recentValidatedCacheLimit = 20

	// staleThreshold is the maximum depth of the acceptable stale block.
	staleThreshold = 11
)

const (
	commitInterruptNone int32 = iota
	commitInterruptNewHead
	commitInterruptResubmit
	commitInterruptTimeout
)

// environment is the worker's current environment and holds all
// information of the block validation.
type environment struct {
	signer  types.Signer
	size    uint32        // almost accurate block size,
	gasPool *core.GasPool // available gas used to pack transactions
	evm     *vm.EVM

	header *types.Header

	witness *stateless.Witness
}

type worker struct {
	config      *minivalidatorconfig.Config
	chainConfig *params.ChainConfig
	engine      consensus.Engine
	eth         Backend
	chain       *core.BlockChain

	// Subscriptions
	// mux          *event.TypeMux
	chainHeadCh  chan core.FinalizedHeaderEvent
	chainHeadSub event.Subscription
	// TODO: add more events for workers to process (eg when block is discarded by the node)

	// Channels
	newWorkCh          chan *newWorkReq
	startCh            chan struct{}
	exitCh             chan struct{}
	resubmitIntervalCh chan time.Duration

	wg sync.WaitGroup

	// atomic status counters
	running atomic.Bool // The indicator whether the consensus engine is running or not.
	syncing atomic.Bool // The indicator whether the node is still syncing.

	// recommit is the time interval to re-create validating work
	recommit time.Duration

	// Test hooks
	resubmitHook      func(time.Duration, time.Duration) // Method to call upon updating resubmitting interval.
	recentMinedBlocks *lru.Cache
}

// newWorkReq represents a request for new validating work submitting with relative interrupt notifier.
type newWorkReq struct {
	interruptCh chan int32
	timestamp   int64
}

func newWorker(config *minivalidatorconfig.Config, engine consensus.Engine, eth Backend, init bool) *worker {
	log.Trace("Creating new MiniValidator worker")
	recentMinedBlocks, _ := lru.New(recentValidatedCacheLimit)
	chainConfig := eth.BlockChain().Config()
	worker := &worker{
		config:             config,
		chainConfig:        chainConfig,
		engine:             engine,
		eth:                eth,
		chain:              eth.BlockChain(),
		chainHeadCh:        make(chan core.FinalizedHeaderEvent, chainHeadChanSize),
		newWorkCh:          make(chan *newWorkReq),
		startCh:            make(chan struct{}, 1),
		exitCh:             make(chan struct{}),
		resubmitIntervalCh: make(chan time.Duration),
		recentMinedBlocks:  recentMinedBlocks,
	}
	// Subscribe events for blockchain
	log.Trace("Subscribing to chain head event")
	worker.chainHeadSub = eth.BlockChain().SubscribeFinalizedHeaderEvent(worker.chainHeadCh)

	worker.wg.Add(1)
	go worker.miniValidatorLoop(config.Recommit)

	// Submit first work to initialize pending state.
	if init {
		worker.startCh <- struct{}{}
	}

	return worker
}

// start sets the running status as 1 and triggers new work submitting.
func (w *worker) start() {
	w.running.Store(true)
	w.startCh <- struct{}{}
}

// stop sets the running status as 0.
func (w *worker) stop() {
	w.running.Store(false)
}

// isRunning returns an indicator whether worker is running or not.
func (w *worker) isRunning() bool {
	return w.running.Load()
}

// close terminates all background threads maintained by the worker.
// Note the worker does not support being closed multiple times.
func (w *worker) close() {
	w.running.Store(false)
	close(w.exitCh)
	w.wg.Wait()
}

// miniValidatorLoop is a standalone goroutine to submit new validating work upon received events.
func (w *worker) miniValidatorLoop(recommit time.Duration) {
	log.Trace("Starting minivalidator worker loop")
	defer w.wg.Done()
	var (
		interruptCh chan int32
		minRecommit = recommit // minimal resubmit interval specified by user.
		timestamp   int64      // timestamp for each round of sealing.
	)

	_ = timestamp

	timer := time.NewTimer(0)
	defer timer.Stop()
	<-timer.C // discard the initial tick

	// commit aborts in-flight transaction execution with given signal and resubmits a new one.
	// commit := func(reason int32) {
	// 	if interruptCh != nil {
	// 		// each commit work will have its own interruptCh to stop work with a reason
	// 		interruptCh <- reason
	// 		close(interruptCh)
	// 	}
	// 	interruptCh = make(chan int32, 1)
	// 	select {
	// 	case w.newWorkCh <- &newWorkReq{interruptCh: interruptCh, timestamp: timestamp}:
	// 	case <-w.exitCh:
	// 		return
	// 	}
	// 	timer.Reset(recommit)
	// }
	// clearPending cleans the stale pending tasks.
	clearPending := func(number uint64) {
	}

	for {
		log.Trace("Minivalidator worker loop iteration")
		select {
		case <-w.startCh:
			log.Trace("Minivalidator worker received start signal")
			clearPending(w.chain.CurrentBlock().Number.Uint64())
			timestamp = time.Now().Unix()

		case head := <-w.chainHeadCh:
			log.Trace("Received chain head event", "number", head.Header.Number.Uint64(), "hash", head.Header.Hash())
			if !w.isRunning() {
				continue
			}
			if interruptCh != nil {
				interruptCh <- commitInterruptNewHead
				close(interruptCh)
				interruptCh = nil
			}
			clearPending(head.Header.Number.Uint64())
			timestamp = time.Now().Unix()
			parlia, ok := w.engine.(*parlia.Parlia)
			if !ok {
				log.Error("Engine is not a Parlia")
				continue
			}
			miniValidatorInTurn, err := parlia.GetMiniValidatorInTurn(head.Header.Number.Uint64())
			if err != nil {
				log.Error("Failed to get mini validator in turn", "err", err)
				continue
			}
			log.Trace("Mini validator in turn", "miniValidatorInTurn", miniValidatorInTurn, "current", parlia.GetMiniValidatorAddress())
			if miniValidatorInTurn != parlia.GetMiniValidatorAddress() {
				log.Trace("Not our turn, must wait")
				continue
			}
			block := w.chain.GetBlock(head.Header.Hash(), head.Header.Number.Uint64())
			if block == nil {
				log.Error("Block not found", "hash", head.Header.Hash(), "number", head.Header.Number.Uint64())
				continue
			}
			err = w.validateBlock(block)
			if err != nil {
				log.Error("Block validation failed", "err", err)
				// TODO: slash validator
				continue
			}
			txHash, err := w.submitValidation(block.Header())
			if err != nil {
				log.Error("Failed to submit validation", "err", err)
				continue
			}
			log.Info("Submitted validation", "txHash", txHash, "blockNumber", block.Number(), "blockHash", block.Hash())
			// commit(commitInterruptNewHead)

		case interval := <-w.resubmitIntervalCh:
			log.Info("Mini validator recommit interval update", "from", minRecommit, "to", interval)
			minRecommit, recommit = interval, interval

			if w.resubmitHook != nil {
				w.resubmitHook(minRecommit, recommit)
			}

		case <-w.exitCh:
			log.Trace("Minivalidator worker received exit signal")
			return
		}
	}
}

func (w *worker) validateBlock(block *types.Block) error {
	// 1. Verify block header
	if err := w.engine.VerifyHeader(w.chain, block.Header()); err != nil {
		return fmt.Errorf("invalid header: %v", err)
	}

	// TODO: extract verifyValidators and verifyTurnLength from finalize
	// if err := w.engine.Finalize(w.chain, block.Header(), block.State(), block.Transactions(), block.Uncles(), block.Receipts(), block.SystemTransactions(), nil, nil, nil); err != nil {
	// 	return fmt.Errorf("invalid block post-transaction state: %v", err)
	// }

	// 2. Verify block body, including transaction trie
	if err := w.chain.Validator().ValidateBody(block); err != nil {
		// Skip the block is already known error, which means it's already validated by the node
		if errors.Is(err, core.ErrKnownBlock) {
			return nil
		}
		return fmt.Errorf("invalid block body: %v", err)
	}

	// // 3. Verify transactions
	// if err := w.verifyTransactions(block); err != nil {
	// 	return fmt.Errorf("invalid transactions: %v", err)
	// }

	// // 4. Verify validator signature
	// if err := w.verifyValidatorSignature(block.Header()); err != nil {
	// 	return fmt.Errorf("invalid validator signature: %v", err)
	// }

	return nil
}

func (w *worker) submitValidation(block *types.Header) (*common.Hash, error) {
	parlia, ok := w.engine.(*parlia.Parlia)
	if !ok {
		return nil, fmt.Errorf("engine is not a Parlia")
	}

	txHash, err := parlia.CommitValidation(block)
	if err != nil {
		// log.Error("Failed to commit validation", "err", err)
		return nil, fmt.Errorf("failed to commit validation: %v", err)
	}

	return txHash, nil
}

// func (w *worker) submitValidation(block *types.Header, signature []byte) error {
// 	parlia, ok := w.engine.(*parlia.Parlia)
// 	if !ok {
// 		return fmt.Errorf("engine is not a Parlia")
// 	}
// 	// Get unsigned transaction from Parlia
// 	unsignedTx, err := parlia.CommitValidation(block, signature)
// 	if err != nil {
// 		return err
// 	}

// 	// Get current nonce
// 	nonce, err := parlia.ethAPI.GetTransactionCount(context.Background(), w.current.signer, rpc.LatestBlockNumber)
// 	if err != nil {
// 		return err
// 	}

// 	// Get current gas price
// 	gasPrice, err := w.eth.SuggestGasPrice(context.Background())
// 	if err != nil {
// 		return err
// 	}

// 	// Create final transaction with proper nonce and gas price
// 	tx := types.NewTransaction(
// 		nonce,
// 		unsignedTx.To(),
// 		unsignedTx.Value(),
// 		unsignedTx.Gas(),
// 		gasPrice,
// 		unsignedTx.Data(),
// 	)

// 	// Sign the transaction
// 	signedTx, err := w.signTxFn(accounts.Account{Address: w.val}, tx, w.chainConfig.ChainID)
// 	if err != nil {
// 		return err
// 	}

// 	// Send to transaction pool
// 	err = w.eth.TxPool().AddLocal(signedTx)
// 	if err != nil {
// 		return err
// 	}

// 	log.Info("Submitted validation",
// 		"txHash", signedTx.Hash(),
// 		"blockNumber", block.Number(),
// 		"blockHash", block.Hash())

// 	return nil
// }
