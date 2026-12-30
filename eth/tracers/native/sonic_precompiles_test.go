package native_test

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/eth/tracers"
	"github.com/ethereum/go-ethereum/params"
	"github.com/stretchr/testify/require"
)

var (
	addedPrecompile = common.Address{0x42}
	ordinaryAccount = common.Address{0x43}
)

func TestConfigPrecompiles_FourByteTracerSkipsCallsToThem(t *testing.T) {
	tracer := startTxTracedWithAddedPrecompile(t, "4byteTracer")
	tracer.OnEnter(1, byte(vm.CALL), common.Address{}, addedPrecompile, []byte{0xaa, 0xaa, 0xaa, 0xaa}, 0, big.NewInt(0))
	tracer.OnEnter(1, byte(vm.CALL), common.Address{}, ordinaryAccount, []byte{0xbb, 0xbb, 0xbb, 0xbb}, 0, big.NewInt(0))

	res, err := tracer.GetResult()
	require.NoError(t, err)
	require.JSONEq(t, `{"0xbbbbbbbb-0": 1}`, string(res))
}

func TestConfigPrecompiles_FlatCallTracerSkipsCallsToThem(t *testing.T) {
	contract := common.Address{0x10}
	tracer := startTxTracedWithAddedPrecompile(t, "flatCallTracer")
	tracer.OnEnter(0, byte(vm.CALL), common.Address{}, contract, nil, 0, big.NewInt(0))
	for _, to := range []common.Address{addedPrecompile, ordinaryAccount} {
		tracer.OnEnter(1, byte(vm.CALL), contract, to, nil, 0, big.NewInt(0))
		tracer.OnExit(1, nil, 0, nil, false)
	}
	tracer.OnExit(0, nil, 0, nil, false)
	tracer.OnTxEnd(&types.Receipt{}, nil)

	res, err := tracer.GetResult()
	require.NoError(t, err)
	var frames []struct {
		Action struct {
			To common.Address `json:"to"`
		} `json:"action"`
	}
	require.NoError(t, json.Unmarshal(res, &frames))
	var called []common.Address
	for _, frame := range frames {
		called = append(called, frame.Action.To)
	}
	require.Equal(t, []common.Address{contract, ordinaryAccount}, called)
}

// startTxTracedWithAddedPrecompile starts the named tracer on a transaction run
// by an EVM that adds addedPrecompile to the fork's precompiles.
func startTxTracedWithAddedPrecompile(t *testing.T, name string) *tracers.Tracer {
	t.Helper()
	tracer, err := tracers.DefaultDirectory.New(name, &tracers.Context{}, nil, params.MainnetChainConfig)
	require.NoError(t, err)
	evm := vm.NewEVM(vm.BlockContext{BlockNumber: big.NewInt(0)}, nil, params.MainnetChainConfig, vm.Config{
		Precompiles: vm.PrecompiledContracts{addedPrecompile: nil},
	})
	t.Cleanup(evm.Release)
	tracer.OnTxStart(evm.GetVMContext(), types.NewTx(&types.LegacyTx{}), common.Address{})
	return tracer
}
