package vm

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/holiman/uint256"
)

// This file pins the Config.CheckCall hook: it is asked once about every call and
// creation that ran without error, given that call's snapshot. If it rejects the
// call, its revert data is returned, the state is undone and the gas left is kept.
// Calls that do nothing because the account is missing are not checked.

func TestCheckCall_RevertsSuccessfulCallIfHookReturnsData(t *testing.T) {
	ret := []byte("ret")
	failure := errors.New("failed")
	returning := func(revertData []byte) func(int) []byte {
		return func(snapshot int) []byte {
			if snapshot != 7 {
				t.Errorf("expected snapshot 7, got %d", snapshot)
			}
			return revertData
		}
	}
	for name, test := range map[string]struct {
		hook        func(int) []byte
		err         error
		expectedRet []byte
		expectedErr error
	}{
		"no hook":                  {nil, nil, ret, nil},
		"accepted":                 {returning(nil), nil, ret, nil},
		"rejected":                 {returning([]byte("rejected")), nil, []byte("rejected"), ErrExecutionReverted},
		"rejected with empty data": {returning([]byte{}), nil, []byte{}, ErrExecutionReverted},
		"failed call":              {returning([]byte("rejected")), failure, ret, failure},
	} {
		t.Run(name, func(t *testing.T) {
			evm := &EVM{Config: Config{CheckCall: test.hook}}
			got, err := evm.checkCall(7, ret, test.err)
			if !bytes.Equal(got, test.expectedRet) || err != test.expectedErr {
				t.Errorf("expected %q and error %v, got %q and error %v", test.expectedRet, test.expectedErr, got, err)
			}
		})
	}
}

func TestCheckCall_RevertsEveryKindOfCallIfHookReturnsData(t *testing.T) {
	slot, value, revertData := common.Hash{}, common.Hash{31: 1}, []byte("rejected")
	withoutCode, statePrecompile := common.Address{0x04}, common.Address{0x05}
	entryPoints := slices.Concat(
		evmCallEntryPoints,
		[]evmCallEntryPoint{
			{
				name: "Call without code",
				invoke: func(evm *EVM) ([]byte, common.Address, GasBudget, error) {
					ret, gas, err := evm.Call(interceptorCaller, withoutCode, nil, interceptorSuppliedGas, uint256.NewInt(1))
					return ret, common.Address{}, gas, err
				},
			},
			{
				name: "Call to precompile",
				invoke: func(evm *EVM) ([]byte, common.Address, GasBudget, error) {
					ret, gas, err := evm.Call(interceptorCaller, common.BytesToAddress([]byte{0x01}), nil, interceptorSuppliedGas, uint256.NewInt(1))
					return ret, common.Address{}, gas, err
				},
			},
			{
				name: "Call to state precompile",
				invoke: func(evm *EVM) ([]byte, common.Address, GasBudget, error) {
					ret, gas, err := evm.Call(interceptorCaller, statePrecompile, nil, interceptorSuppliedGas, uint256.NewInt(0))
					return ret, common.Address{}, gas, err
				},
			},
			{
				name: "Create deploying code",
				invoke: func(evm *EVM) ([]byte, common.Address, GasBudget, error) {
					initCode := []byte{byte(PUSH1), 1, byte(PUSH1), 0, byte(RETURN)}
					return evm.Create(interceptorCaller, initCode, interceptorSuppliedGas, uint256.NewInt(0))
				},
			},
		},
	)
	rejections := map[string]bool{"accepted": false, "rejected": true}
	for _, entryPoint := range entryPoints {
		// spends state gas by storing to slot 1, which a static call cannot do
		code := []byte{byte(PUSH1), 1, byte(PUSH1), 1, byte(SSTORE)}
		if entryPoint.name == "StaticCall" {
			code = []byte{byte(STOP)}
		}
		for name, reject := range rejections {
			t.Run(entryPoint.name+" "+name, func(t *testing.T) {
				evm := amsterdam8037EVM(newCallInterceptorTestEvm(t).StateDB)
				evm.StateDB.AddBalance(interceptorCaller, uint256.NewInt(1), tracing.BalanceChangeUnspecified)
				evm.StateDB.SetCode(interceptorTarget, code, tracing.CodeChangeUnspecified)
				evm.Config.StatePrecompiles = map[common.Address]PrecompiledStateContract{statePrecompile: &statePrecompileStub{}}
				previous, checked := evm.StateDB.Snapshot(), 0
				evm.Config.CheckCall = func(snapshot int) []byte {
					checked++
					if snapshot != previous+1 {
						t.Errorf("expected the snapshot of the call, %d, got %d", previous+1, snapshot)
					}
					evm.StateDB.SetState(interceptorCaller, slot, value)
					if reject {
						return revertData
					}
					return nil
				}

				ret, address, gas, err := entryPoint.invoke(evm)

				if checked != 1 {
					t.Fatalf("expected EVM.%s to be checked once, got %d", entryPoint.name, checked)
				}
				stored := evm.StateDB.GetState(interceptorCaller, slot)
				if !reject {
					if err != nil || stored != value {
						t.Errorf("expected success and the state to be kept, got error %v and value %v", err, stored)
					}
					return
				}
				if !errors.Is(err, ErrExecutionReverted) || string(ret) != string(revertData) {
					t.Errorf("expected a revert with %q, got error %v with %q", revertData, err, ret)
				}
				if gas.IsZero() || gas.UsedStateGas != 0 {
					t.Errorf("expected the gas left to be kept and the state gas to be refilled, got %v", gas)
				}
				if stored != (common.Hash{}) {
					t.Errorf("expected the state to be undone, got value %v", stored)
				}
				if size := evm.StateDB.GetCodeSize(address); size != 0 {
					t.Errorf("expected no deployed code, got %d byte(s)", size)
				}
			})
		}
	}
}

func TestCheckCall_ChecksNestedCalls(t *testing.T) {
	outer := common.Address{0x04}
	// calls interceptorTarget without gas or value and returns whether it succeeded
	code := slices.Concat(
		bytes.Repeat([]byte{byte(PUSH1), 0}, 5), []byte{byte(PUSH20)}, interceptorTarget[:],
		[]byte{byte(PUSH1), 0, byte(CALL), byte(PUSH1), 0, byte(MSTORE), byte(PUSH1), 32, byte(PUSH1), 0, byte(RETURN)},
	)
	for name, test := range map[string]struct {
		revertData []byte
		success    byte
	}{
		"accepted": {nil, 1},
		"rejected": {[]byte("rejected"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			evm := newCallInterceptorTestEvm(t)
			evm.StateDB.SetCode(outer, code, tracing.CodeChangeUnspecified)
			evm.Config.CheckCall = func(int) []byte {
				if evm.depth == 0 {
					return nil // the outer call
				}
				return test.revertData
			}
			ret, _, err := evm.Call(interceptorCaller, outer, nil, interceptorSuppliedGas, uint256.NewInt(0))
			if err != nil || !bytes.Equal(ret, common.LeftPadBytes([]byte{test.success}, 32)) {
				t.Errorf("expected the nested call to return %d, got %x and error %v", test.success, ret, err)
			}
		})
	}
}

func TestCheckCall_DoesNotCheckFailedCalls(t *testing.T) {
	for _, entryPoint := range evmCallEntryPoints {
		if entryPoint.createsAddress {
			continue // does not run interceptorTarget
		}
		t.Run(entryPoint.name, func(t *testing.T) {
			evm := newCallInterceptorTestEvm(t)
			evm.StateDB.SetCode(interceptorTarget, []byte{byte(INVALID)}, tracing.CodeChangeUnspecified)
			evm.Config.CheckCall = func(int) []byte {
				t.Error("expected a failed call not to be checked")
				return nil
			}
			if _, _, _, err := entryPoint.invoke(evm); err == nil {
				t.Error("expected the call to fail")
			}
		})
	}
}

func TestCheckCall_DoesNotCheckZeroValueCallsToMissingAccounts(t *testing.T) {
	evm := amsterdam8037EVM(newCallInterceptorTestEvm(t).StateDB)
	evm.Config.CheckCall = func(int) []byte { return []byte("rejected") }
	if _, _, err := evm.Call(interceptorCaller, interceptorTarget, nil, interceptorSuppliedGas, uint256.NewInt(0)); err != nil {
		t.Errorf("expected an unchecked success, got error %v", err)
	}
}
