package minivalidator

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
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
	"github.com/ethereum/go-ethereum/rpc"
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

	// the size of batch to lookup skipped blocks via one evm call
	skippedBlocksBatchSize = 20

	// the maximum depth of the historical skipped blocks to scan
	maxHistoricalScanDepth = 256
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
	skippedBlocksCh    chan []rpc.BlockNumber

	wg sync.WaitGroup

	// atomic status counters
	running atomic.Bool // The indicator whether the consensus engine is running or not.
	syncing atomic.Bool // The indicator whether the node is still syncing.

	// recommit is the time interval to re-create validating work
	recommit time.Duration

	// Test hooks
	resubmitHook func(time.Duration, time.Duration) // Method to call upon updating resubmitting interval.

	// Last checked block number
	lastCheckedBlock uint64
}

// newWorkReq represents a request for new validating work submitting with relative interrupt notifier.
type newWorkReq struct {
	interruptCh chan int32
	timestamp   int64
}

func newWorker(config *minivalidatorconfig.Config, engine consensus.Engine, eth Backend, init bool) *worker {
	log.Trace("Creating new MiniValidator worker")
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
		skippedBlocksCh:    make(chan []rpc.BlockNumber, 100),
	}
	// Subscribe events for blockchain
	log.Trace("Subscribing to chain head event")
	worker.chainHeadSub = eth.BlockChain().SubscribeFinalizedHeaderEvent(worker.chainHeadCh)

	worker.wg.Add(4)
	go worker.miniValidatorLoop()
	go worker.longScanLoop()
	go worker.skippedBlocksLoop()
	go worker.emergencyWatcher()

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
	w.resubmitIntervalCh <- w.recommit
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
func (w *worker) miniValidatorLoop() {
	log.Trace("Starting minivalidator worker loop")
	defer w.wg.Done()
	var (
		interruptCh chan int32
		minRecommit = w.recommit // minimal resubmit interval specified by user.
		timestamp   int64        // timestamp for each round of sealing.
	)

	_ = timestamp

	timer := time.NewTimer(w.recommit)
	defer timer.Stop()
	// <-timer.C // discard the initial tick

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
			startTime := time.Now()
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
			go w.checkSkippedBlocks(head.Header.Number.Uint64())
			miniValidatorInTurn, err := parlia.GetMiniValidatorInTurn(head.Header.Hash(), head.Header.Number.Uint64())
			if err != nil {
				log.Error("Failed to get mini validator in turn", "err", err)
				continue
			}
			log.Trace("Mini validator in turn", "miniValidatorInTurn", miniValidatorInTurn, "current", parlia.GetMiniValidatorAddress())
			if miniValidatorInTurn != parlia.GetMiniValidatorAddress() {
				log.Trace("Not our turn, must wait")
				continue
			}
			log.Trace("Our turn, validating block")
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
			timeTaken := time.Since(startTime)
			log.Info("Submitted validation", "txHash", txHash, "blockNumber", block.Number(), "blockHash", block.Hash(), "timeTaken", common.PrettyDuration(timeTaken))

		case interval := <-w.resubmitIntervalCh:
			log.Info("Mini validator recommit interval update", "from", minRecommit, "to", interval)
			minRecommit, w.recommit = interval, interval

			if w.resubmitHook != nil {
				w.resubmitHook(minRecommit, w.recommit)
			}

		case <-w.exitCh:
			log.Trace("Minivalidator worker received exit signal")
			return
		}
	}
}

func (w *worker) checkSkippedBlocks(currentBlock uint64) {
	startTime := time.Now()
	parlia, ok := w.engine.(*parlia.Parlia)
	if !ok {
		log.Error("Engine is not a Parlia")
		return
	}

	var fromBlock uint64
	if currentBlock > skippedBlocksBatchSize {
		fromBlock = currentBlock - skippedBlocksBatchSize
	} else {
		fromBlock = 0
	}

	toBlock := currentBlock

	if fromBlock > math.MaxInt64 || toBlock > math.MaxInt64 {
		log.Error("checkSkippedBlocks block number bounds are too big", "from", fromBlock, "to", toBlock)
		return
	}

	log.Debug("Checking skipped blocks", "from", fromBlock, "to", toBlock)
	skippedBlocks, err := parlia.LookupSkippedBlocks(
		rpc.BlockNumber(fromBlock),
		rpc.BlockNumber(toBlock),
		skippedBlocksBatchSize)
	if err != nil {
		log.Error("Failed to lookup skipped blocks", "err", err)
		return
	}

	timeTaken := time.Since(startTime)
	if len(skippedBlocks) > 0 {
		log.Info("Found skipped blocks", "blocks", skippedBlocks, "timeTaken", common.PrettyDuration(timeTaken))
		w.skippedBlocksCh <- skippedBlocks
	} else {
		log.Debug("No skipped blocks found", "from", fromBlock, "to", toBlock)
	}
}

// A loop function to scan for the skipped blocks in the minivalidator node boot
func (w *worker) longScanLoop() {
	defer w.wg.Done()

	// Wait for the worker to start running
	for !w.isRunning() {
		select {
		case <-w.exitCh:
			return
		case <-time.After(time.Second):
			// Check again after 1 second
		}
	}

	parlia, ok := w.engine.(*parlia.Parlia)
	if !ok {
		log.Error("Engine is not a Parlia")
		return
	}

	log.Info("Starting long scan loop for skipped blocks")

	// Initialize scan range if not set
	currentBlockNumber := w.chain.CurrentBlock().Number
	if !currentBlockNumber.IsInt64() {
		log.Error("Current block number is not an int64")
		return
	}
	currentBlock := currentBlockNumber.Int64()
	log.Debug("Long scan current block", "blockNumber", currentBlock)
	// Decrement current block, because it could not have been validated yet
	if currentBlock == 0 {
		log.Info("Long scan current block is 0, stopping")
		return
	}
	currentBlock -= 1
	// maximum supported scan depth is 256 due to solidity blockhash limitations
	if w.config.SkippedBlocksScanDepth > math.MaxInt64 {
		log.Error("Skipped blocks scan depth is too big")
		return
	}
	scanDepth := int64(w.config.SkippedBlocksScanDepth)
	if scanDepth > maxHistoricalScanDepth {
		log.Warn("Maximum supported scan depth is 256, switching to it", "requested", scanDepth)
		scanDepth = maxHistoricalScanDepth
	}
	var stopScanAt int64
	if currentBlock > scanDepth {
		stopScanAt = currentBlock - scanDepth
	} else {
		stopScanAt = 0
	}
	log.Debug("Long scan stop scan at", "stopScanAt", stopScanAt)

	// Check if the block number was not pruned
	// NOTE: stopScanAt will always be positive here
	stopScanBlockHash := w.chain.GetCanonicalHash(uint64(stopScanAt))
	if stopScanBlockHash == (common.Hash{}) || w.chain.GetBlock(stopScanBlockHash, uint64(currentBlock)) == nil {
		// Fetch the earliest available block in the database
		tail, err := w.chain.AncientTail()
		if err != nil {
			log.Error("Failed to get ancient tail", "err", err)
		}
		log.Warn("Long scan earliest block number is not available, changing the scan depth", "stopScanAt", stopScanAt, "earliestAvailableBlock", tail)
		if tail > math.MaxInt64 {
			log.Error("Ancient tail is too big")
			return
		}
		stopScanAt = int64(tail)
	}

	// Update last checked block
	// NOTE: currentBlock will always be positive here
	w.lastCheckedBlock = uint64(currentBlock)

	ticker := time.NewTicker(5 * time.Second) // Scan every 5 seconds
	defer ticker.Stop()

	for {
		select {
		case <-w.exitCh:
			log.Trace("Long scan loop exiting")
			return
		case <-ticker.C:
			if !w.isRunning() {
				continue
			}
			log.Trace("Long scan loop iteration")

			// If we've caught up to current block, stop scanning
			if currentBlock <= stopScanAt {
				log.Info("Long scan loop caught up to the earliest block, stopping")
				return
			}

			var fromBlock int64 = currentBlock - skippedBlocksBatchSize
			if fromBlock < int64(stopScanAt) {
				fromBlock = int64(stopScanAt)
			}

			toBlock := currentBlock
			log.Debug("Scanning for skipped blocks", "from", fromBlock, "to", toBlock)

			if fromBlock > math.MaxInt64 || toBlock > math.MaxInt64 {
				log.Error("fromBlock or toBlock is too big")
				return
			}

			// Lookup skipped blocks in this range
			skippedBlocks, err := parlia.LookupSkippedBlocks(
				rpc.BlockNumber(fromBlock),
				rpc.BlockNumber(toBlock),
				skippedBlocksBatchSize)
			if err != nil {
				log.Error("Failed to lookup skipped blocks in long scan", "err", err)
				continue
			}

			if len(skippedBlocks) > 0 {
				log.Info("Found skipped blocks in historical scan",
					"blocks", skippedBlocks,
					"range", fmt.Sprintf("%d-%d", fromBlock, toBlock))

				// Process each skipped block
				skippedBlocksToSubmit := []rpc.BlockNumber{}
				for _, blockNum := range skippedBlocks {
					if blockNum <= 0 {
						continue
					}

					// Skip the block if it's too old
					if blockNum < rpc.BlockNumber(currentBlock-maxHistoricalScanDepth) {
						log.Debug("Historical block is too old to validate", "blockNum", blockNum)
						continue
					}

					// Check if we're the validator for this block
					miniValidatorsInTurn, err := parlia.GetMiniValidatorsInTurnForSkippedBlock(uint64(blockNum))
					if err != nil {
						log.Error("Failed to get mini validator in turn for skipped block",
							"blockNum", blockNum, "err", err)
						continue
					}

					if !slices.Contains(miniValidatorsInTurn, parlia.GetMiniValidatorAddress()) {
						log.Debug("Not our turn for skipped block", "blockNum", blockNum)
						skippedBlocksToSubmit = append(skippedBlocksToSubmit, blockNum)
						continue
					}

					log.Trace("Our turn for skipped block", "blockNum", blockNum)

					// Try to get and validate the block
					blockHash := w.chain.GetCanonicalHash(uint64(blockNum))
					if blockHash == (common.Hash{}) {
						log.Warn("Cannot find canonical hash for skipped block", "blockNum", blockNum)
						continue
					}

					block := w.chain.GetBlock(blockHash, uint64(blockNum))
					if block == nil {
						log.Warn("Cannot find block for skipped validation",
							"blockNum", blockNum, "hash", blockHash)
						continue
					}

					log.Info("Validating historical skipped block",
						"blockNum", blockNum, "hash", block.Hash())

					// Validate the block
					err = w.validateBlock(block)
					if err != nil {
						log.Error("Historical block validation failed",
							"blockNum", blockNum, "err", err)
						continue
					}

					// Submit validation
					txHash, err := w.submitValidation(block.Header())
					if err != nil {
						log.Error("Failed to submit historical validation",
							"blockNum", blockNum, "err", err)
						continue
					}

					log.Info("Submitted historical validation",
						"txHash", txHash, "blockNumber", blockNum, "blockHash", block.Hash())
				}

				if len(skippedBlocksToSubmit) > 0 {
					go func() {
						time.Sleep(3 * time.Second)
						w.skippedBlocksCh <- skippedBlocksToSubmit
					}()
				}
			}
			currentBlock -= skippedBlocksBatchSize

			ticker.Reset(6 * time.Second)
		}
	}
}

// Watches skipped blocks channel and validates and submits them
func (w *worker) skippedBlocksLoop() {
	defer w.wg.Done()

	// Map to store already validated blocks
	skippedBlocksCache := make(map[rpc.BlockNumber]bool)
	for {
		select {
		case <-w.exitCh:
			return

		case skippedBlocks := <-w.skippedBlocksCh:
			if !w.isRunning() {
				continue
			}
			parlia, ok := w.engine.(*parlia.Parlia)
			if !ok {
				log.Error("Engine is not a Parlia")
				continue
			}
			// sort and deduplicate the skipped blocks
			sort.Slice(skippedBlocks, func(i, j int) bool {
				return skippedBlocks[i] < skippedBlocks[j]
			})
			skippedBlocks = slices.Compact(skippedBlocks)
			log.Debug("Got skipped blocks to validate", "blocks", skippedBlocks)
			resubmitSkipped := []rpc.BlockNumber{}
			for _, blockNum := range skippedBlocks {
				if skippedBlocksCache[blockNum] {
					log.Debug("Skipped block already validated", "blockNum", blockNum)
					continue
				}
				startTime := time.Now()
				// Re-check the block status
				skippedBlocks, err := parlia.LookupSkippedBlocks(
					rpc.BlockNumber(blockNum),
					rpc.BlockNumber(blockNum+1),
					1)
				if err != nil {
					log.Error("Failed to check skipped block status", "err", err)
				}
				if len(skippedBlocks) <= 0 || skippedBlocks[0] != blockNum {
					log.Debug("Recently skipped block status changed, no need to validate it", "blockNum", blockNum)
					continue
				}
				// Check if out turn to validate this block
				miniValidatorsInTurn, err := parlia.GetMiniValidatorsInTurnForSkippedBlock(uint64(blockNum))
				if err != nil {
					log.Error("Failed to get mini validator in turn for skipped block",
						"blockNum", int64(blockNum), "err", err)
					continue
				}

				if !slices.Contains(miniValidatorsInTurn, parlia.GetMiniValidatorAddress()) {
					log.Debug("Not our turn for skipped block", "blockNum", blockNum)
					resubmitSkipped = append(resubmitSkipped, blockNum)
					continue
				}

				block := w.chain.GetBlock(w.chain.GetCanonicalHash(uint64(blockNum)), uint64(blockNum))
				if block == nil {
					log.Warn("Cannot find block for skipped validation",
						"blockNum", int64(blockNum))
					continue
				}

				log.Info("Validating recently skipped block",
					"blockNum", int64(blockNum), "hash", block.Hash())

				err = w.validateBlock(block)
				if err != nil {
					log.Error("Recently skipped block validation failed",
						"blockNum", blockNum, "err", err)
					continue
				}

				log.Info("Submitting recently skipped block validation",
					"blockNum", int64(blockNum), "hash", block.Hash())

				txHash, err := w.submitValidation(block.Header())
				if err != nil {
					log.Error("Failed to submit recently skipped validation",
						"blockNum", blockNum, "err", err)
					continue
				}

				timeTaken := time.Since(startTime)
				log.Info("Submitted recently skipped validation",
					"txHash", txHash, "blockNumber", int64(blockNum), "blockHash", block.Hash(), "timeTaken", common.PrettyDuration(timeTaken))
				skippedBlocksCache[blockNum] = true
			}
			if len(resubmitSkipped) > 0 {
				go func() {
					log.Debug("We have skipped blocks to resubmit after 3 seconds", "blocks", resubmitSkipped)
					time.Sleep(3 * time.Second)
					w.skippedBlocksCh <- resubmitSkipped
				}()
			}
			lastSupportedBlock := w.chain.CurrentBlock().Number.Int64() - maxHistoricalScanDepth
			for blockNum := range skippedBlocksCache {
				if blockNum < rpc.BlockNumber(lastSupportedBlock) {
					log.Debug("Dropping skipped block from cache, too old to validate", "blockNum", blockNum, "lastSupportedBlock", lastSupportedBlock)
					delete(skippedBlocksCache, blockNum)
				}
			}
		}
	}
}

// Watches for emergency mode and starts the emergency block miner
func (w *worker) emergencyWatcher() {
	defer w.wg.Done()

	// Wait for the worker to start running
	for !w.isRunning() {
		select {
		case <-w.exitCh:
			return
		case <-time.After(time.Second):
			// Check again after 1 second
		}
	}

	parlia, ok := w.engine.(*parlia.Parlia)
	if !ok {
		log.Error("Engine is not a Parlia")
		return
	}

	log.Info("Starting emergency watcher")

	ticker := time.NewTicker(3 * time.Second) // Scan every 5 seconds
	defer ticker.Stop()

	for {
		select {
		case <-w.exitCh:
			log.Trace("Emergency watcher exiting")
			return
		case <-ticker.C:
			if !w.isRunning() {
				continue
			}

			if parlia.CheckEmergencyMode(w.chain) {
				log.Info("Activating emergency block miner")
				w.eth.StartEmergencyBlockMiner(parlia.GetMiniValidatorAddress())
			}

			ticker.Reset(3 * time.Second)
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
		if errors.Is(err, core.ErrKnownBlock) || errors.Is(err, consensus.ErrPrunedAncestor) {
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

	// Do not submit validation if the node is syncing
	if w.syncing.Load() {
		log.Debug("Node is syncing, skipping validation")
		return nil, errors.New("node is syncing")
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
