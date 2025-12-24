package parlia

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/systemcontracts"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/log"
)

// reinitializeAtroxContract reinitialize Atrox MiniValidator contract
func (p *Parlia) reinitializeAtroxContract(state vm.StateDB, header *types.Header, chain core.ChainContext,
	txs *[]*types.Transaction, receipts *[]*types.Receipt, receivedTxs *[]*types.Transaction, usedGas *uint64, mining bool, tracer *tracing.Hooks,
) error {
	// method
	method := "reinitialize"

	// initialize contracts
	contracts := []string{
		systemcontracts.MiniValidatorContract,
	}
	// get packed data
	data, err := p.miniValidatorABI.Pack(method)
	if err != nil {
		log.Error("Unable to pack tx for reinitialize atrox mini validator contract", "error", err)
		return err
	}
	for _, c := range contracts {
		msg := p.getSystemMessage(header.Coinbase, common.HexToAddress(c), data, common.Big0)
		// apply message
		log.Info("reinitialize atrox contract", "block number", header.Number.Uint64(), "contract", c)
		err = p.applyTransaction(msg, state, header, chain, txs, receipts, receivedTxs, usedGas, mining, tracer)
		if err != nil {
			return err
		}
	}
	return nil
}
