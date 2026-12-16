package vm

// checkCall returns the result of a call or creation that started at snapshot
// and ended with ret and err, reverted if Config.CheckCall rejects its success.
func (evm *EVM) checkCall(snapshot int, ret []byte, err error) ([]byte, error) {
	if err == nil && evm.Config.CheckCall != nil {
		if revertData := evm.Config.CheckCall(snapshot); revertData != nil {
			return revertData, ErrExecutionReverted
		}
	}
	return ret, err
}
