package js

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
)

func TestConfigPrecompiles_JsTracerRecognizesThem(t *testing.T) {
	tracer, err := newJsTracer(`{
		fault: function() {},
		result: function() {
			return [
				isPrecompiled(toAddress('4200000000000000000000000000000000000000')),
				isPrecompiled(toAddress('4300000000000000000000000000000000000000')),
			];
		}
	}`, nil, nil, params.MainnetChainConfig)
	if err != nil {
		t.Fatal(err)
	}
	evm := vm.NewEVM(vm.BlockContext{BlockNumber: big.NewInt(0)}, &dummyStatedb{}, params.MainnetChainConfig, vm.Config{
		Precompiles: vm.PrecompiledContracts{{0x42}: nil},
	})
	defer evm.Release()
	tracer.OnTxStart(evm.GetVMContext(), types.NewTx(&types.LegacyTx{}), common.Address{})

	res, err := tracer.GetResult()
	if err != nil {
		t.Fatal(err)
	}
	if want := `[true,false]`; string(res) != want {
		t.Errorf("expected isPrecompiled to report %s for the added precompile and an ordinary account, got %s", want, res)
	}
}
