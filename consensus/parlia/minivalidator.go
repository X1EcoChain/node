package parlia

import (
	"context"
	"errors"
	"math"
	"math/big"

	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/systemcontracts"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/internal/ethapi"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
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
	// 2. sort by voting power
	eValidators, eVotingPowers, eVoteAddrs := getTopValidatorsByVotingPower(validatorItems, maxElectedMiniValidators)

	log.Debug("updateMiniValidatorSet", "eValidators", eValidators, "eVotingPowers", eVotingPowers, "eVoteAddrs", eVoteAddrs)
	// 3. update validator set to system contract
	method := "updateMiniValidatorSet"
	data, err := p.miniValidatorABI.Pack(method, eValidators)
	if err != nil {
		log.Error("Unable to pack tx for updateMiniValidatorSet", "error", err)
		return err
	}

	// get system message
	msg := p.getSystemMessage(header.Coinbase, common.HexToAddress(systemcontracts.MiniValidatorContract), data, common.Big0)
	// apply message
	return p.applyTransaction(msg, state, header, chain, txs, receipts, receivedTxs, usedGas, mining, tracer)
}

func (p *Parlia) getMiniValidatorSet(blockNr *rpc.BlockNumberOrHash) ([]common.Address, map[common.Address]*types.BLSPublicKey, error) {
	// block
	// blockNr := rpc.BlockNumberOrHashWithHash(blockHash, false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // cancel when we are finished consuming integers

	// method
	method := "getLivingMiniValidators"
	data, err := p.miniValidatorABI.Pack(method)
	if err != nil {
		log.Error("Unable to pack tx for getLivingMiniValidators", "error", err)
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

	var valSet []common.Address
	var voteAddrSet []types.BLSPublicKey
	if err := p.miniValidatorABI.UnpackIntoInterface(&[]interface{}{&valSet, &voteAddrSet}, method, result); err != nil {
		return nil, nil, err
	}

	voteAddrMap := make(map[common.Address]*types.BLSPublicKey, len(valSet))
	for i := 0; i < len(valSet); i++ {
		voteAddrMap[valSet[i]] = &(voteAddrSet)[i]
	}
	return valSet, voteAddrMap, nil
}

func (p *Parlia) GetMiniValidatorInTurn(blockNumber uint64) (common.Address, error) {
	blockNr := rpc.BlockNumberOrHashWithNumber(rpc.BlockNumber(blockNumber))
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

func (p *Parlia) getValidationMessage(block *types.Header) ([]byte, error) {
	message, err := rlp.EncodeToBytes([]interface{}{block.Hash(), block.Number, block.Time, p.val})
	if err != nil {
		return nil, err
	}
	return message, nil
}

func (p *Parlia) SetTransactionAPI(txAPI *ethapi.TransactionAPI) {
	p.txAPI = txAPI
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
		From: &p.val,
		To:   &toAddress,
		Data: (*hexutil.Bytes)(&data),
	}

	tx, err := txAPI.FillTransaction(context.Background(), txArgs)
	if err != nil {
		return nil, err
	}

	// 3. Sign the transaction
	signedTx, err := p.signTxFn(accounts.Account{Address: p.val}, tx.Tx, p.chainConfig.ChainID)
	if err != nil {
		return nil, err
	}

	// 4. Send the transaction
	txHash, err := txAPI.SendRawTransaction(context.Background(), signedTx.Data())
	if err != nil {
		return nil, err
	}

	return &txHash, nil
}

func (p *Parlia) GetMiniValidatorAddress() common.Address {
	return p.val
}

func (p *Parlia) GetMiniValidatorSet() ([]common.Address, error) {
	valSet, _, err := p.getMiniValidatorSet(nil)
	if err != nil {
		return nil, err
	}
	return valSet, nil
}
