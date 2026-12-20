package identity

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"sort"
	"strings"
)

// Browser account references are opaque document IDs. The internal account ID
// doubles as a WebAuthn user handle and must not enter the console or its URLs.
func AccountRef(id string) string { return Key("account", id) }
func (a *Admin) Resolve(ref string) (string, error) {
	if !strings.HasPrefix(ref, "account-") || len(ref) != len(AccountRef("")) {
		return "", ErrInvalid
	}
	row, found, err := accountRow(a.tx, ref)
	if err != nil || !found {
		return "", err
	}
	return row.ID, nil
}

// Map both current and retained legacy audit events before filtering, even
// when the account has since been deleted. Non-account targets keep their IDs.
func (e AuditEvent) browserView() AuditEvent {
	switch e.Actor {
	case "", "operator", "unverified":
	default:
		e.Actor = AccountRef(e.Actor)
	}
	if e.Target != "" && !strings.HasPrefix(e.Action, "client-") && e.Action != "signing-keys" && e.Action != "retry-mail" && e.Action != appearanceKey && e.Action != smtpKey && e.Action != termsKey && e.Action != noticeKey {
		e.Target = AccountRef(e.Target)
	}
	return e
}

// AccountFilter separates the optional exact-address search from list
// continuations. No addresses are sent to the storage index.
func (a *Admin) Users(f AdminFilter, email string) ([]AdminAccount, string, error) {
	f.ActorID, f.Current = a.actor, a.session
	if email == "" && f.AccountID == "" {
		return a.tx.s.AdminAccounts(a.tx, f)
	}
	rows := []AdminAccount{}
	if (email != "" && f.AccountID != "") || f.Cursor != "" || (f.Status != "" && f.Status != "active" && f.Status != "suspended") {
		return nil, "", ErrInvalid
	}
	id := f.AccountID
	var normalized string
	if email != "" {
		var err error
		normalized, err = address(email)
		if err != nil {
			return nil, "", err
		}
		found, err := a.tx.Get(a.tx.s.privateKey("email", normalized), &id)
		if err != nil || !found {
			return rows, "", err
		}
	}
	account, found, err := accountRow(a.tx, Key("account", id))
	if err != nil {
		return nil, "", err
	}
	if email != "" && (!found || account.Email != normalized) {
		return nil, "", ErrUnavailable
	}
	if found && (f.Status == "" || f.Status == account.Status) && (f.Admin == nil || *f.Admin == account.Admin) {
		rows = append(rows, account)
	}
	return rows, "", nil
}

type AdminDetail struct {
	AdminAccount
	Passkeys            []map[string]string `json:"passkeys"`
	RecoveryPending     bool                `json:"recovery_pending"`
	SessionCount        int                 `json:"session_count"`
	SessionCountPartial bool                `json:"session_count_partial"`
}

func (a *Admin) Detail(id string) (AdminDetail, error) {
	target, err := a.target(id)
	if err != nil {
		return AdminDetail{}, err
	}
	out := AdminDetail{AdminAccount: AdminAccount{Staff: target.Staff, ID: id, Email: target.Email, Status: target.Status, Admin: target.Admin}}
	for _, key := range target.Keys {
		out.Passkeys = append(out.Passkeys, map[string]string{"id": Key("passkey", key.ID)})
	}
	var window recoveryWindow
	found, err := a.tx.Get(Key("recovery-window", id), &window)
	if err != nil {
		return AdminDetail{}, err
	}
	s := a.tx.s
	out.RecoveryPending = found && target.Status == "active" && window.History == s.History && window.Revision == target.Revision && s.Now().Before(window.Until)
	sessions, cursor, err := s.AdminSessions(a.tx, AdminFilter{ActorID: a.actor, Current: a.session, AccountID: id})
	out.SessionCount = len(sessions)
	out.SessionCountPartial = cursor != ""
	return out, err
}

type AdminConsent struct {
	ClientID string   `json:"client_id"`
	Claims   []string `json:"claims"`
}

func (a *Admin) Consents(id, cursor string) ([]AdminConsent, string, error) {
	if _, err := a.target(id); err != nil {
		return nil, "", err
	}
	s := a.tx.s
	if s.ClientIDsTx == nil {
		return nil, "", ErrUnavailable
	}
	ids, err := s.ClientIDsTx(a.tx)
	if err != nil {
		return nil, "", err
	}
	ids = slices.Clone(ids)
	sort.Strings(ids)
	// Include the complete effective ID set to reject a cursor when a client
	// has been inserted earlier in the list.
	scope, _ := json.Marshal([]any{"consents", s.Issuer, s.History, a.actor, a.session, id, ids})
	cipher, err := s.cursorCipher()
	if err != nil {
		return nil, "", err
	}
	if cursor != "" {
		if len(cursor) > maxCursorBytes {
			return nil, "", ErrInvalid
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		if err != nil || base64.RawURLEncoding.EncodeToString(raw) != cursor {
			return nil, "", ErrInvalid
		}
		clear, err := cipher.Open(nil, nil, raw, scope)
		if err != nil {
			return nil, "", ErrInvalid
		}
		index, found := slices.BinarySearch(ids, string(clear))
		if !found {
			return nil, "", ErrInvalid
		}
		ids = ids[index+1:]
	}
	next := ""
	if len(ids) > 20 {
		ids = ids[:20]
		next = base64.RawURLEncoding.EncodeToString(cipher.Seal(nil, nil, []byte(ids[19]), scope))
	}
	rows := []AdminConsent{}
	for _, client := range ids {
		connection, err := a.tx.Connection(id, client)
		if err != nil {
			return nil, "", err
		}
		if connection.Connected && len(connection.Claims) > 0 {
			rows = append(rows, AdminConsent{client, connection.Claims})
		}
	}
	return rows, next, nil
}
