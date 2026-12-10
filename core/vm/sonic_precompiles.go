package vm

import (
	"maps"
	"slices"

	"github.com/ethereum/go-ethereum/common"
)

// ActivePrecompiles returns the addresses of the fork's precompiles followed by
// those added through Config.Precompiles.
func (evm *EVM) ActivePrecompiles() []common.Address {
	addresses := ActivePrecompiles(evm.chainRules)
	if len(evm.Config.Precompiles) == 0 {
		return addresses
	}
	added := slices.SortedFunc(maps.Keys(evm.Config.Precompiles), common.Address.Cmp)
	return append(slices.Clip(addresses), added...)
}

// IsPrecompile reports whether addr is one of the precompiles this EVM
// dispatches to. Config.StatePrecompiles are not included.
func (evm *EVM) IsPrecompile(addr common.Address) bool {
	_, ok := evm.precompile(addr)
	return ok
}
