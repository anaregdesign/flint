package identity

import (
	"encoding/json"
	"time"
)

// Acceptance records the actual translation shown, including fallback. Edition
// changes are independent of individual RP terms and claim sharing.
type Acceptance struct {
	Version  string    `json:"version"`
	Language string    `json:"language"`
	Digest   string    `json:"digest"`
	At       time.Time `json:"at"`
	Previous string    `json:"previous,omitempty"`
}

type AccountCenter struct {
	Account  string        `json:"account"`
	Terms    TermsView     `json:"terms"`
	Required bool          `json:"terms_required"`
	Accepted []Acceptance  `json:"accepted"`
	Notice   Terms         `json:"notice"`
	Deletion *DeletionCase `json:"deletion,omitempty"`
}

func (t *Tx) agreements(id string) (TermsView, []Acceptance, bool, error) {
	v, err := t.s.Terms(t)
	if err != nil {
		return TermsView{}, nil, false, err
	}
	accepted := []Acceptance{}
	if _, err = t.Get(Key("accepted", id), &accepted); err != nil {
		return TermsView{}, nil, false, err
	}
	required := v.DefaultLanguage != "" && (len(accepted) == 0 || accepted[len(accepted)-1].Version != v.Version)
	return v, accepted, required, nil
}

// NeedsTerms guards the same edition and decision as the OIDC transaction.
func (t *Tx) NeedsTerms(id string) (bool, error) {
	_, _, need, err := t.agreements(id)
	return need, err
}

func (t *Tx) Center(raw string) (AccountCenter, error) {
	var out AccountCenter
	_, a, err := t.s.Session(t, raw)
	if err != nil {
		return out, err
	}
	out.Account = AccountRef(a.ID)
	out.Terms, out.Accepted, out.Required, err = t.agreements(a.ID)
	if err != nil {
		return out, err
	}
	notice, err := t.Notice()
	if err != nil {
		return out, err
	}
	out.Notice = notice.Terms
	out.Deletion, err = t.readCase(out.Account)
	return out, err
}

func (t *Tx) AcceptTerms(raw, account, version, language string) error {
	_, a, err := t.s.Session(t, raw)
	if err != nil {
		return err
	}
	if account != AccountRef(a.ID) {
		return ErrUnauthorized
	}
	v, accepted, required, err := t.agreements(a.ID)
	if err != nil {
		return err
	}
	if !required || v.Version != version {
		return ErrConflict
	}
	body := v.Texts[language]
	if body == "" {
		return ErrInvalid
	}
	if err = t.archive(v); err != nil {
		return err
	}
	entry := Acceptance{Version: version, Language: language, Digest: Digest([]byte(body)), At: t.s.Now().UTC()}
	if len(accepted) > 0 {
		entry.Previous = accepted[len(accepted)-1].Version
	}
	if err = t.Create(Key("decision", a.ID, version), entry, time.Time{}); err != nil {
		return err
	}
	// The recent list is a bounded projection. Every decision is accessible
	// through the predecessor chain even after it leaves this list.
	if len(accepted) >= 32 {
		accepted = accepted[len(accepted)-31:]
	}
	accepted = append(accepted, entry)
	if err = t.Put(Key("accepted", a.ID), accepted, time.Time{}); err != nil {
		return err
	}
	return t.Audit(a.ID, a.ID, "accept-terms")
}

const noticeKey = "announcement"

// A single current announcement uses the same translation validation as
// terms but an independent revision and no acceptance semantics.
func (t *Tx) Notice() (TermsView, error) {
	var r termsRecord
	found, err := t.Get(noticeKey, &r)
	if err != nil {
		return TermsView{}, err
	}
	if !found {
		r.Texts = map[string]string{}
	} else if r.Revision == "" || !r.Terms.valid() {
		return TermsView{}, ErrUnavailable
	}
	return TermsView{Terms: r.Terms, Version: Key(noticeKey, t.s.Issuer, t.s.History, r.Revision)}, nil
}

func (a *Admin) SetNotice(change TermsView) (TermsView, error) {
	if !a.canChange || a.staff != "" {
		return TermsView{}, ErrForbidden
	}
	a.canChange = false
	if change.Version == "" || !change.Terms.valid() {
		return TermsView{}, ErrInvalid
	}
	v, err := a.tx.Notice()
	if err != nil {
		return TermsView{}, err
	}
	if v.Version != change.Version {
		return TermsView{}, ErrConflict
	}
	r := termsRecord{Terms: change.Terms, Revision: Random()}
	if err = a.tx.Put(noticeKey, r, time.Time{}); err != nil {
		return TermsView{}, err
	}
	if err = a.tx.Audit(a.actor, noticeKey, noticeKey); err != nil {
		return TermsView{}, err
	}
	return a.tx.Notice()
}

type ServiceAccess struct {
	ClientID  string   `json:"client_id"`
	Connected bool     `json:"connected"`
	Claims    []string `json:"claims"`
}

// Read connection details in bounded batches. Every change to a user's
// connections writes the same version marker. Its outer guard, the session,
// and the client registry are all checked at final commit.
func (t *Tx) serviceAccess(id string) ([]ServiceAccess, error) {
	if _, err := t.Get(Key("linkstate", id), nil); err != nil {
		return nil, err
	}
	clients, err := t.centerClients()
	if err != nil {
		return nil, err
	}
	out := []ServiceAccess{}
	for len(clients) > 0 {
		page := t.s.Begin(t.ctx)
		n := min(20, len(clients))
		for _, client := range clients[:n] {
			c, err := page.Connection(id, client)
			if err != nil {
				return nil, err
			}
			if c.Connected || c.GrantGeneration > 1 {
				out = append(out, ServiceAccess{client, c.Connected, c.Claims})
			}
		}
		if err = page.Commit(); err != nil {
			return nil, err
		}
		clients = clients[n:]
	}
	return out, nil
}

func (t *Tx) centerClients() ([]string, error) {
	if t.s.ClientIDsTx != nil {
		return t.s.ClientIDsTx(t)
	}
	if t.s.ClientIDs != nil {
		return t.s.ClientIDs(), nil
	}
	return nil, ErrUnavailable
}

// Export is a positive allowlist. Never serialize Account, credentials, session
// references, authentication factors or internal account IDs into the download.
type PersonalData struct {
	Issuer            string            `json:"issuer"`
	ExportedAt        time.Time         `json:"exported_at"`
	Email             string            `json:"email"`
	Profile           map[string]string `json:"profile"`
	Avatar            []byte            `json:"avatar_png_base64,omitempty"`
	Keys              []KeySummary      `json:"passkeys"`
	RecoveryLocked    bool              `json:"recovery_locked"`
	ExternalLinked    bool              `json:"external_linked"`
	RecoveryCodeCount int               `json:"recovery_code_count"`
	Accepted          []Acceptance      `json:"accepted"`
	Services          []ServiceAccess   `json:"services"`
	Deletion          *DeletionCase     `json:"deletion,omitempty"`
}

type KeySummary struct {
	Label   string    `json:"label,omitempty"`
	Created time.Time `json:"created_at,omitzero"`
}

func (t *Tx) Export(raw, proof string) (PersonalData, error) {
	var data PersonalData
	_, a, err := t.s.authorizeEdit(t, raw, proof)
	if err != nil {
		return data, err
	}
	data.Issuer, data.ExportedAt, data.Email = t.s.Issuer, t.s.Now().UTC(), a.Email
	data.RecoveryLocked = a.Admin || a.RecoveryLocked
	data.ExternalLinked, data.RecoveryCodeCount = a.ExternalKey != "", len(a.RecoveryCodes)
	data.Profile = map[string]string{}
	if _, err = t.Get(Key("profile", a.ID), &data.Profile); err != nil {
		return data, err
	}
	delete(data.Profile, RetiredUsername)
	if _, err = t.Get(Key("avatar", a.ID), &data.Avatar); err != nil {
		return data, err
	}
	for _, k := range a.Keys {
		data.Keys = append(data.Keys, KeySummary{k.Label, k.CreatedAt})
	}
	data.Accepted = []Acceptance{}
	if _, err = t.Get(Key("accepted", a.ID), &data.Accepted); err != nil {
		return data, err
	}
	data.Deletion, err = t.readCase(AccountRef(a.ID))
	if err != nil {
		return data, err
	}
	data.Services, err = t.serviceAccess(a.ID)
	if err != nil {
		return data, err
	}
	return data, t.Audit(a.ID, a.ID, "export")
}

// Only the separate, restricted case remains for follow-up with offline RPs.
// It must contain neither credentials nor contact details.
func (t *Tx) DeleteCenter(id string) error {
	if err := t.retireDecisions(id); err != nil {
		return err
	}
	k := Key("linkstate", id)
	if _, err := t.Get(k, nil); err != nil {
		return err
	}
	if err := t.Delete(k); err != nil {
		return err
	}
	c, err := t.readCase(AccountRef(id))
	if err != nil || c == nil {
		return err
	}
	c.Deleted = true
	return t.saveCase(c)
}

// Bound Flashlight document size even for the largest admitted client IDs.
func validCaseSize(c *DeletionCase) bool {
	b, err := json.Marshal(c)
	return err == nil && len(b) <= 224<<10
}
