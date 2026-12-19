package sdk

import "github.com/stdotwork/pluxy/sdk/protocol"

func AccountSecrets(a protocol.Account) []string {
	return protocol.AccountSecrets(a)
}
