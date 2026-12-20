package identity

import "encoding/json"

// Authenticator separates browser serialization and signature verification
// from the account state machine. A registration must require a resident key.
type Authenticator interface {
	Begin(mode string, a *Account, displayName string) (options, state json.RawMessage, err error)
	UserHandle(response json.RawMessage) (string, error)
	Finish(mode string, a *Account, state, response json.RawMessage) (Credential, error)
}
