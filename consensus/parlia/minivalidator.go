package parlia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"sort"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/systemcontracts"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/eth/tracers"
	"github.com/ethereum/go-ethereum/internal/ethapi"
	"github.com/ethereum/go-ethereum/internal/ethapi/override"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/rpc"
)

const (
	maxHistoricalScanBatchSize = 256 // maximum batch size for evm call during skipped blocks scan
)

func (p *Parlia) getMiniValidatorElectionInfo(blockNr rpc.BlockNumberOrHash) ([]ValidatorItem, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	method := "getMiniValidatorElectionInfo"
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))

	data, err := p.miniValidatorABI.Pack(method, big.NewInt(0), big.NewInt(0))
	if err != nil {
		log.Error("Unable to pack tx for getMiniValidatorElectionInfo", "error", err)
		return nil, err
	}
	msgData := (hexutil.Bytes)(data)

	result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
		Gas:  &gas,
		To:   &toAddress,
		Data: &msgData,
	}, &blockNr, nil, nil)
	if err != nil {
		return nil, err
	}

	var validators []common.Address
	var votingPowers []*big.Int
	var voteAddrs [][]byte
	var totalLength *big.Int
	if err := p.miniValidatorABI.UnpackIntoInterface(&[]interface{}{&validators, &votingPowers, &voteAddrs, &totalLength}, method, result); err != nil {
		return nil, err
	}
	if totalLength.Int64() != int64(len(validators)) || totalLength.Int64() != int64(len(votingPowers)) || totalLength.Int64() != int64(len(voteAddrs)) {
		return nil, errors.New("validator length not match")
	}

	validatorItems := make([]ValidatorItem, len(validators))
	for i := 0; i < len(validators); i++ {
		validatorItems[i] = ValidatorItem{
			address:     validators[i],
			votingPower: votingPowers[i],
			voteAddress: voteAddrs[i],
		}
	}

	return validatorItems, nil
}

func (p *Parlia) getMaxElectedMiniValidators(blockNr rpc.BlockNumberOrHash) (maxElectedMiniValidators *big.Int, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	method := "maxElectedMiniValidators"
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))

	data, err := p.miniValidatorABI.Pack(method)
	if err != nil {
		log.Error("Unable to pack tx for maxElectedMiniValidators", "error", err)
		return nil, err
	}
	msgData := (hexutil.Bytes)(data)

	result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
		Gas:  &gas,
		To:   &toAddress,
		Data: &msgData,
	}, &blockNr, nil, nil)
	if err != nil {
		return nil, err
	}

	if err := p.miniValidatorABI.UnpackIntoInterface(&maxElectedMiniValidators, method, result); err != nil {
		return nil, err
	}

	return maxElectedMiniValidators, nil
}

func (p *Parlia) updateMiniValidatorSet(state vm.StateDB, header *types.Header, chain core.ChainContext,
	txs *[]*types.Transaction, receipts *[]*types.Receipt, receivedTxs *[]*types.Transaction, usedGas *uint64, mining bool, tracer *tracing.Hooks,
) error {
	// 1. get all mini validators and its voting power
	blockNr := rpc.BlockNumberOrHashWithHash(header.ParentHash, false)
	validatorItems, err := p.getMiniValidatorElectionInfo(blockNr)
	if err != nil {
		return err
	}
	maxElectedMiniValidators, err := p.getMaxElectedMiniValidators(blockNr)
	if err != nil {
		return err
	}

	log.Debug("updateMiniValidatorSet", "validatorItems", validatorItems, "maxElectedMiniValidators", maxElectedMiniValidators)
	abi := p.miniValidatorABI
	var packArgs []interface{}
	if !p.chainConfig.IsMelanochaita(header.Number, header.Time) {
		// 2. sort by voting power if before melanochaita
		abi = p.miniValidatorABIBeforeMelanochaita
		eValidators, eVotingPowers, eVoteAddrs := getTopValidatorsByVotingPower(validatorItems, maxElectedMiniValidators)
		log.Debug("updateMiniValidatorSet", "eValidators", eValidators, "eVotingPowers", eVotingPowers, "eVoteAddrs", eVoteAddrs)
		packArgs = []interface{}{eValidators}
	}

	// 3. update validator set to system contract
	method := "updateMiniValidatorSet"
	data, err := abi.Pack(method, packArgs...)
	if err != nil {
		log.Error("Unable to pack tx for updateMiniValidatorSet", "error", err)
		return err
	}

	// get system message
	msg := p.getSystemMessage(header.Coinbase, common.HexToAddress(systemcontracts.MiniValidatorContract), data, common.Big0)
	// apply message
	return p.applyTransaction(msg, state, header, chain, txs, receipts, receivedTxs, usedGas, mining, tracer)
}

func (p *Parlia) getMiniValidatorSet(blockNr *rpc.BlockNumberOrHash) ([]common.Address, []common.Address, error) {
	// block
	// blockNr := rpc.BlockNumberOrHashWithHash(blockHash, false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // cancel when we are finished consuming integers

	// method
	method := "getCurrentMiniValidatorSet"
	data, err := p.miniValidatorABI.Pack(method)
	if err != nil {
		log.Error("Unable to pack tx for getCurrentMiniValidatorSet", "error", err)
		return nil, nil, err
	}
	// call
	msgData := (hexutil.Bytes)(data)
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))
	result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
		Gas:  &gas,
		To:   &toAddress,
		Data: &msgData,
	}, blockNr, nil, nil)
	if err != nil {
		return nil, nil, err
	}

	var consensusAddresses []common.Address
	var operatorAddresses []common.Address
	if err := p.miniValidatorABI.UnpackIntoInterface(&[]interface{}{&consensusAddresses, operatorAddresses}, method, result); err != nil {
		return nil, nil, err
	}

	return consensusAddresses, operatorAddresses, nil
}

func (p *Parlia) GetLastValidationHeight(blockNr *rpc.BlockNumberOrHash) (uint64, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // cancel when we are finished consuming integers

	// method
	method := "lastValidationHeight"
	data, err := p.miniValidatorABI.Pack(method)
	if err != nil {
		log.Error("Unable to pack tx for lastValidationHeight", "error", err)
		return 0, err
	}
	// call
	msgData := (hexutil.Bytes)(data)
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))
	result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
		Gas:  &gas,
		To:   &toAddress,
		Data: &msgData,
	}, blockNr, nil, nil)
	if err != nil {
		return 0, err
	}

	var lastValidationHeight *big.Int
	if err := p.miniValidatorABI.UnpackIntoInterface(&lastValidationHeight, method, result); err != nil {
		return 0, err
	}

	return lastValidationHeight.Uint64(), nil
}

func (p *Parlia) GetMiniValidatorInTurn(contextBlock common.Hash, blockNumber uint64) (common.Address, error) {
	log.Trace("GetMiniValidatorInTurn", "blockNumber", blockNumber, "currentBlockNumber", p.ethAPI.BlockNumber())
	blockNr := rpc.BlockNumberOrHashWithHash(contextBlock, false)

	valSet, _, err := p.getMiniValidatorSet(&blockNr)
	if err != nil || len(valSet) == 0 {
		return common.Address{}, err
	}

	turn := blockNumber % uint64(len(valSet))
	if turn >= uint64(len(valSet)) {
		return common.Address{}, errors.New("turn calculations is out of range of mini validator set")
	}

	return valSet[turn], nil
}

func (p *Parlia) GetMiniValidatorsInTurnForSkippedBlock(blockNumber uint64) ([]common.Address, error) {
	valSet, _, err := p.getMiniValidatorSet(nil)
	if err != nil || len(valSet) == 0 {
		return nil, err
	}

	lastValidationHeight, err := p.GetLastValidationHeight(nil)
	if err != nil {
		return nil, err
	}

	skippedBlocks := int64(lastValidationHeight) - int64(blockNumber)
	if skippedBlocks <= 0 {
		return nil, nil
	}

	turn := blockNumber % uint64(len(valSet))
	var inTurn []common.Address
	if turn+uint64(skippedBlocks) < uint64(len(valSet)) {
		inTurn = valSet[turn : turn+uint64(skippedBlocks)]
	} else {
		sliceRight := min(uint64(skippedBlocks)-uint64(len(valSet))+turn, turn)
		inTurn = slices.Concat(valSet[0:sliceRight], valSet[turn:])
	}

	log.Trace("GetMiniValidatorsInTurnForSkippedBlock", "inTurn", inTurn)
	return inTurn, nil
}

func (p *Parlia) getValidationMessage(block *types.Header) ([]byte, error) {
	uint256Ty, _ := abi.NewType("uint256", "", nil)
	bytes32Ty, _ := abi.NewType("bytes32", "bytes32", nil)

	arguments := abi.Arguments{
		{
			Type: bytes32Ty,
		},
		{
			Type: uint256Ty,
		},
	}

	message, _ := arguments.Pack(
		block.Hash(),
		block.Number,
	)

	return message, nil
}

func (p *Parlia) SetTransactionAPI(txAPI *ethapi.TransactionAPI) {
	p.txAPI = txAPI
}

func (p *Parlia) SetTraceAPI(traceAPI *tracers.API) {
	p.traceAPI = traceAPI
}

func (p *Parlia) CommitValidation(block *types.Header) (*common.Hash, error) {
	message, err := p.getValidationMessage(block)
	if err != nil {
		return nil, err
	}
	txAPI := p.txAPI
	if txAPI == nil {
		return nil, errors.New("txAPI is not set")
	}
	signature, err := txAPI.Sign(p.val, message)
	if err != nil {
		return nil, err
	}
	// 1. Pack the transaction data using the ABI
	method := "commitValidation"
	data, err := p.miniValidatorABI.Pack(method,
		block.Number,
		block.Hash(),
		([]byte)(signature),
	)
	if err != nil {
		log.Error("Unable to pack tx for commitValidation", "error", err)
		return nil, err
	}

	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	txArgs := ethapi.TransactionArgs{
		From:                 &p.val,
		To:                   &toAddress,
		Data:                 (*hexutil.Bytes)(&data),
		MaxFeePerGas:         (*hexutil.Big)(big.NewInt(0)),
		MaxPriorityFeePerGas: (*hexutil.Big)(big.NewInt(0)),
	}

	blockNr := rpc.BlockNumberOrHashWithNumber(rpc.PendingBlockNumber)
	estimateGas, err := p.ethAPI.EstimateGas(context.Background(), txArgs, &blockNr, nil, nil)
	if err != nil {
		log.Error("Unable to estimate gas for commitValidation", "error", err)
		// Trace call on error
		blockNr := rpc.BlockNumberOrHashWithNumber(rpc.BlockNumber(p.ethAPI.BlockNumber()))
		tracer := "callTracer"
		trace, err := p.traceAPI.TraceCall(context.Background(), txArgs, blockNr, &tracers.TraceCallConfig{
			TraceConfig: tracers.TraceConfig{
				Tracer: &tracer,
			},
			BlockOverrides: &override.BlockOverrides{
				Number: (*hexutil.Big)(big.NewInt(int64(p.ethAPI.BlockNumber() + 1))),
			},
		})
		if err != nil {
			log.Error("Unable to call commitValidation", "error", err)
			return nil, err
		}
		formattedTrace, _ := json.MarshalIndent(trace, "", "  ")
		log.Error("commitValidation", "trace", string(formattedTrace))
	} else {
		log.Debug("commitValidation", "estimateGas", estimateGas)
	}

	txHash, err := txAPI.SendTransaction(context.Background(), txArgs)
	if err != nil {
		return nil, err
	}

	return &txHash, nil
}

func (p *Parlia) LookupSkippedBlocks(blockFrom rpc.BlockNumber, blockTo rpc.BlockNumber, batchSize int64) ([]rpc.BlockNumber, error) {
	if batchSize <= 0 || batchSize > maxHistoricalScanBatchSize {
		return nil, errors.New("batchSize is out of bounds")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	method := "getSkippedValidations"
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))

	skippedBlocks := make([]rpc.BlockNumber, 0)
	for i := int64(blockFrom); i < int64(blockTo); i += batchSize {
		from := i
		to := i + batchSize
		if to > int64(blockTo) {
			to = int64(blockTo)
		}
		log.Debug("getSkippedValidations", "from", from, "to", to)
		data, err := p.miniValidatorABI.Pack(method, big.NewInt(from), big.NewInt(to))
		if err != nil {
			log.Error("Unable to pack tx for getSkippedValidations", "error", err)
			return nil, err
		}
		msgData := (hexutil.Bytes)(data)

		blockNr := rpc.BlockNumberOrHashWithNumber(rpc.PendingBlockNumber)
		result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
			Gas:  &gas,
			To:   &toAddress,
			Data: &msgData,
		}, &blockNr, nil, nil)

		if err != nil {
			log.Error("Unable to call getSkippedValidations", "error", err)
			return nil, err
		}

		var skippedBlocksBatch []*big.Int
		if err := p.miniValidatorABI.UnpackIntoInterface(&skippedBlocksBatch, method, result); err != nil {
			log.Error("Unable to unpack tx for getSkippedValidations", "error", err)
			return nil, err
		}
		for _, blockNumber := range skippedBlocksBatch {
			skippedBlocks = append(skippedBlocks, rpc.BlockNumber(blockNumber.Int64()))
		}
	}

	log.Debug("LookupSkippedBlocks", "skippedBlocks", skippedBlocks)
	return skippedBlocks, nil
}

func (p *Parlia) GetMiniValidatorAddress() common.Address {
	return p.val
}

func (p *Parlia) GetMiniValidatorVoteAddress(validator *common.Address) (types.BLSPublicKey, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // cancel when we are finished consuming integers

	if validator == nil {
		validator = &p.val
	}

	// method
	method := "getMiniValidatorVoteAddress"
	data, err := p.miniValidatorABI.Pack(method, *validator)
	if err != nil {
		log.Error("Unable to pack tx for getMiniValidatorVoteAddress", "error", err)
		return types.BLSPublicKey{}, err
	}
	// call
	msgData := (hexutil.Bytes)(data)
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))
	result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
		Gas:  &gas,
		To:   &toAddress,
		Data: &msgData,
	}, nil, nil, nil)
	if err != nil {
		return types.BLSPublicKey{}, err
	}

	var voteAddr types.BLSPublicKey
	if err := p.miniValidatorABI.UnpackIntoInterface(&voteAddr, method, result); err != nil {
		return types.BLSPublicKey{}, err
	}
	if len(voteAddr) != types.BLSPublicKeyLength {
		voteAddr = types.BLSPublicKey{}
	}

	return voteAddr, nil
}

func (p *Parlia) GetMiniValidatorSet() ([]common.Address, error) {
	valSet, _, err := p.getMiniValidatorSet(nil)
	if err != nil {
		return nil, err
	}
	return valSet, nil
}

func (p *Parlia) getBackupValidatorsList(blockNr *rpc.BlockNumberOrHash, extraValidator *common.Address) ([]common.Address, map[common.Address]*types.BLSPublicKey, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // cancel when we are finished consuming integers

	// method
	method := "getBackupValidatorsList"
	data, err := p.miniValidatorABI.Pack(method)
	if err != nil {
		log.Error("Unable to pack tx for getBackupValidatorsList", "error", err)
		return nil, nil, err
	}
	// call
	msgData := (hexutil.Bytes)(data)
	toAddress := common.HexToAddress(systemcontracts.MiniValidatorContract)
	gas := (hexutil.Uint64)(uint64(math.MaxUint64 / 2))
	result, err := p.ethAPI.Call(ctx, ethapi.TransactionArgs{
		Gas:  &gas,
		To:   &toAddress,
		Data: &msgData,
	}, blockNr, nil, nil)
	if err != nil {
		return nil, nil, err
	}

	var backupValidators []common.Address
	var voteAddrs [][]byte
	if err := p.miniValidatorABI.UnpackIntoInterface(&[]interface{}{&backupValidators, &voteAddrs}, method, result); err != nil {
		return nil, nil, err
	}

	if len(backupValidators) != len(voteAddrs) {
		return nil, nil, fmt.Errorf("getBackupValidatorsList invariant violated: backupValidators and voteAddrs length mismatch: %d != %d", len(backupValidators), len(voteAddrs))
	}

	voteAddrMap := make(map[common.Address]*types.BLSPublicKey, len(backupValidators))
	for i := 0; i < len(backupValidators); i++ {
		zeroAddr := types.BLSPublicKey{}
		if len(voteAddrs[i]) == types.BLSPublicKeyLength {
			voteAddrMap[backupValidators[i]] = (*types.BLSPublicKey)(voteAddrs[i])
		} else {
			voteAddrMap[backupValidators[i]] = &zeroAddr
		}
	}

	if extraValidator == nil {
		log.Debug("Adding yourself to the backup validator list")
		extraValidator = &p.val
	}
	if !slices.Contains(backupValidators, *extraValidator) {
		backupValidators = append(backupValidators, *extraValidator)
		extraVoteAddr, err := p.GetMiniValidatorVoteAddress(extraValidator)
		if err != nil {
			return nil, nil, err
		}
		voteAddrMap[*extraValidator] = &extraVoteAddr
	}

	// Sort validators by address (following the pattern from prepareValidators)
	sort.Sort(validatorsAscending(backupValidators))
	// Deduplicate the validators
	backupValidators = slices.Compact(backupValidators)
	// Remove zero values
	// backupValidators = slices.DeleteFunc(backupValidators, func(val common.Address) bool {
	// 	return voteAddrMap[val] == nil
	// })

	log.Debug("getBackupValidatorsList", "backupValidators", backupValidators, "voteAddrs", voteAddrMap)

	return backupValidators, voteAddrMap, nil
}
