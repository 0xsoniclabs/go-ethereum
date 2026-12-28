package vm

import (
	"bytes"
	"crypto/sha256"
	"math/big"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

type precompileStub struct{}

const precompileStubGas = 1234

var precompileStubOutput = []byte("precompile-output")

func (precompileStub) RequiredGas([]byte) uint64  { return precompileStubGas }
func (precompileStub) Run([]byte) ([]byte, error) { return precompileStubOutput, nil }
func (precompileStub) Name() string               { return "STUB" }

func TestConfigPrecompiles_AreDispatchedFromEveryCallKind(t *testing.T) {
	var (
		caller     = common.Address{0x01}
		precompile = common.Address{0x42}
		zero       = uint256.NewInt(0)
	)
	calls := map[string]func(*EVM, GasBudget) ([]byte, GasBudget, error){
		"Call": func(evm *EVM, gas GasBudget) ([]byte, GasBudget, error) {
			return evm.Call(caller, precompile, nil, gas, zero)
		},
		"CallCode": func(evm *EVM, gas GasBudget) ([]byte, GasBudget, error) {
			return evm.CallCode(caller, precompile, nil, gas, zero)
		},
		"DelegateCall": func(evm *EVM, gas GasBudget) ([]byte, GasBudget, error) {
			return evm.DelegateCall(caller, caller, precompile, nil, gas, zero)
		},
		"StaticCall": func(evm *EVM, gas GasBudget) ([]byte, GasBudget, error) {
			return evm.StaticCall(caller, precompile, nil, gas)
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			evm := newConfigPrecompilesTestEvm(t, PrecompiledContracts{precompile: precompileStub{}})

			ret, gasLeft, err := call(evm, NewGasBudget(100_000, 0))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(ret, precompileStubOutput) {
				t.Errorf("expected the precompile's output %q, got %q", precompileStubOutput, ret)
			}
			if got, want := gasLeft.ExecutionGas, uint64(100_000-precompileStubGas); got != want {
				t.Errorf("expected %d gas left after the precompile's charge, got %d", want, got)
			}
		})
	}
}

func TestConfigPrecompiles_ExtendTheForkSet(t *testing.T) {
	added := common.Address{0x42}
	sha256Address := common.BytesToAddress([]byte{0x02})
	evm := newConfigPrecompilesTestEvm(t, PrecompiledContracts{added: precompileStub{}})

	for _, address := range []common.Address{added, sha256Address} {
		if !evm.IsPrecompile(address) {
			t.Errorf("expected %v to be a precompile", address)
		}
	}
	if evm.IsPrecompile(common.Address{0x43}) {
		t.Errorf("expected an unregistered address not to be a precompile")
	}

	ret, _, err := evm.StaticCall(common.Address{0x01}, sha256Address, []byte("abc"), NewGasBudget(100_000, 0))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := sha256.Sum256([]byte("abc")); !bytes.Equal(ret, want[:]) {
		t.Errorf("expected the fork's sha256 precompile to keep working, got %x", ret)
	}
	if _, found := PrecompiledContractsHomestead[added]; found {
		t.Errorf("registering a precompile modified the fork's precompile set")
	}
}

func TestConfigPrecompiles_UnsetKeepsVanillaBehavior(t *testing.T) {
	registrations := map[string]PrecompiledContracts{
		"nil map":                       nil,
		"empty map":                     {},
		"registered at another address": {common.Address{0x43}: precompileStub{}},
	}
	target := common.Address{0x42}
	for name, registered := range registrations {
		t.Run(name, func(t *testing.T) {
			evm := newConfigPrecompilesTestEvm(t, registered)
			if evm.IsPrecompile(target) {
				t.Errorf("expected %v not to be a precompile", target)
			}
			suppliedGas := NewGasBudget(100_000, 0)
			ret, gasLeft, err := evm.StaticCall(common.Address{0x01}, target, nil, suppliedGas)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(ret) != 0 {
				t.Errorf("expected no return data from a call to an empty account, got %q", ret)
			}
			if gasLeft.ExecutionGas != suppliedGas.ExecutionGas {
				t.Errorf("expected the supplied gas to be returned unchanged, got %v", gasLeft)
			}
		})
	}
}

type cacheablePrecompileStub struct {
	precompileStub
	output string
}

func (p cacheablePrecompileStub) Run([]byte) ([]byte, error) { return []byte(p.output), nil }
func (cacheablePrecompileStub) Cacheable() bool              { return true }

func TestConfigPrecompiles_DoNotShareCachedResults(t *testing.T) {
	address := common.Address{0x42}
	cache := NewPrecompileCache()
	for _, output := range []string{"first", "second"} {
		evm := newConfigPrecompilesTestEvm(t, PrecompiledContracts{address: cacheablePrecompileStub{output: output}})
		evm.SetPrecompileCache(cache)
		ret, _, err := evm.StaticCall(common.Address{0x01}, address, []byte("input"), NewGasBudget(100_000, 0))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(ret) != output {
			t.Errorf("expected the output of the EVM's own precompile %q, got %q", output, ret)
		}
	}
}

func TestConfigPrecompiles_ActivePrecompilesListsTheAddedOnes(t *testing.T) {
	rules := params.Rules{}
	forkAddresses := slices.Clone(ActivePrecompiles(rules))

	evm := newConfigPrecompilesTestEvm(t, nil)
	if got := evm.ActivePrecompiles(); !slices.Equal(got, forkAddresses) {
		t.Errorf("expected only the fork's precompiles without registrations, got %v", got)
	}

	evm = newConfigPrecompilesTestEvm(t, PrecompiledContracts{
		{0x43}: precompileStub{},
		{0x42}: precompileStub{},
	})
	want := append(slices.Clone(forkAddresses), common.Address{0x42}, common.Address{0x43})
	if got := evm.ActivePrecompiles(); !slices.Equal(got, want) {
		t.Errorf("expected %v, got %v", want, got)
	}
	if got := ActivePrecompiles(rules); !slices.Equal(got, forkAddresses) {
		t.Errorf("listing the added precompiles modified the fork's address list: %v", got)
	}
}

func TestConfigPrecompiles_VMContextListsTheActivePrecompiles(t *testing.T) {
	evm := newConfigPrecompilesTestEvm(t, PrecompiledContracts{{0x42}: precompileStub{}})
	if got, want := evm.GetVMContext().ActivePrecompiles, evm.ActivePrecompiles(); !slices.Equal(got, want) {
		t.Errorf("expected tracers to be handed %v, got %v", want, got)
	}
}

func newConfigPrecompilesTestEvm(t *testing.T, precompiles PrecompiledContracts) *EVM {
	t.Helper()
	stateDB, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		t.Fatalf("failed to create stateDB: %v", err)
	}
	return NewEVM(
		BlockContext{
			BlockNumber: big.NewInt(10),
			CanTransfer: func(StateDB, common.Address, *uint256.Int) bool { return true },
			Transfer:    func(StateDB, common.Address, common.Address, *uint256.Int, *params.Rules) {},
		},
		stateDB,
		&params.ChainConfig{EIP158Block: big.NewInt(0)},
		Config{Precompiles: precompiles},
	)
}
