package identity

import (
	"slices"
	"strings"
	"time"
)

// A case is a request, never authority to delete an account. The operator or
// another administrator must still perform the existing verified deletion.
type DeletionCase struct {
	Account   string                 `json:"account"`
	ID        string                 `json:"id"`
	Version   string                 `json:"version"`
	Requested time.Time              `json:"requested"`
	Deleted   bool                   `json:"deleted"`
	Services  map[string]Disposition `json:"services"`
	Closed    time.Time              `json:"closed,omitzero"`
}

type Disposition struct {
	Status  string    `json:"status"`
	Updated time.Time `json:"updated"`
}

func (t *Tx) readCase(ref string) (*DeletionCase, error) {
	var c DeletionCase
	found, err := t.Get(Key("case", ref), &c)
	if err != nil || !found {
		return nil, err
	}
	if c.Account != ref || c.Version == "" || c.ID == "" || c.Services == nil {
		return nil, ErrUnavailable
	}
	return &c, nil
}

func (t *Tx) saveCase(c *DeletionCase) error {
	c.Version = Random()
	if !validCaseSize(c) {
		return ErrInvalid
	}
	var expires time.Time
	if !c.Closed.IsZero() {
		expires = c.Closed.Add(t.s.AuditTTL)
	}
	return t.Put(Key("case", c.Account), c, expires)
}

func (t *Tx) RequestDeletion(raw, proof string) (*DeletionCase, error) {
	_, a, err := t.s.authorizeEdit(t, raw, proof)
	if err != nil {
		return nil, err
	}
	ref := AccountRef(a.ID)
	prev, err := t.readCase(ref)
	if err != nil {
		return nil, err
	}
	if prev != nil {
		return nil, ErrConflict
	}
	links, err := t.serviceAccess(a.ID)
	if err != nil {
		return nil, err
	}
	c := &DeletionCase{Account: ref, ID: Random(), Requested: t.s.Now().UTC(), Services: map[string]Disposition{}}
	for _, link := range links {
		c.Services[link.ClientID] = Disposition{"pending", c.Requested}
	}
	if err = t.saveCase(c); err != nil {
		return nil, err
	}
	if err = t.AccountEvent(a.ID, "account.deletion_requested"); err != nil {
		return nil, err
	}
	return c, t.Audit(a.ID, a.ID, "request-deletion")
}

// Keep the case and the connection snapshot consistent even if sign-in races
// a deletion request or a completed service review.
func (t *Tx) writeConnection(id, client string, c Connection, exchange bool) error {
	key := Key("linkstate", id)
	if _, err := t.Get(key, nil); err != nil {
		return err
	}
	if err := t.Put(key, Random(), time.Time{}); err != nil {
		return err
	}
	if exchange {
		open, err := t.readCase(AccountRef(id))
		if err != nil {
			return err
		}
		if open != nil {
			if open.Deleted || !open.Closed.IsZero() {
				return ErrConflict
			}
			if open.Services[client].Status != "pending" {
				open.Services[client] = Disposition{"pending", t.s.Now().UTC()}
				if err = t.saveCase(open); err != nil {
					return err
				}
			}
		}
	}
	return t.Put(Key("consent", id, client), c, time.Time{})
}

func (a *Admin) Cases(cursor string) ([]DeletionCase, string, error) {
	if a.staff != "" {
		return nil, "", ErrForbidden
	}
	items := []DeletionCase{}
	filter := AdminFilter{ActorID: a.actor, Current: a.session, Cursor: cursor, Limit: 10}
	_, next, err := a.tx.s.inventory(a.tx, "case", filter, func(key string, _ *Dashboard) error {
		var c DeletionCase
		found, err := a.tx.Get(key, &c)
		if err != nil || !found {
			return err
		}
		if c.Account == "" || key != Key("case", c.Account) || c.ID == "" || c.Version == "" || c.Services == nil {
			return ErrUnavailable
		}
		if c.Closed.IsZero() {
			items = append(items, c)
		}
		return nil
	})
	return items, next, err
}

type CaseChange struct {
	Account  string `json:"account"`
	Version  string `json:"version"`
	ClientID string `json:"client_id"`
	Status   string `json:"status"`
}

func (a *Admin) ReviewDeletion(change CaseChange) (*DeletionCase, error) {
	if !a.canChange || a.staff != "" {
		return nil, ErrForbidden
	}
	a.canChange = false
	if len(change.Account) != len(AccountRef("")) || !strings.HasPrefix(change.Account, "account-") {
		return nil, ErrInvalid
	}
	if change.Account == AccountRef(a.actor) {
		return nil, ErrForbidden
	}
	var account Account
	got, err := a.tx.Get(change.Account, &account)
	if err != nil {
		return nil, err
	}
	if !got || account.ID == "" || AccountRef(account.ID) != change.Account {
		return nil, ErrInvalid
	}
	c, err := a.tx.readCase(change.Account)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Version != change.Version || !c.Closed.IsZero() {
		return nil, ErrConflict
	}
	now := a.tx.s.Now().UTC()
	switch change.Status {
	case "close":
		if change.ClientID != "" || !c.Deleted || account.Status != "" {
			return nil, ErrInvalid
		}
		for _, row := range c.Services {
			if row.Status != "confirmed" {
				return nil, ErrConflict
			}
		}
		c.Closed = now
	case "pending", "follow-up", "confirmed":
		id := change.ClientID
		if id == "" {
			return nil, ErrInvalid
		}
		if _, ok := c.Services[id]; !ok {
			// An administrator can include a previously unrecorded service
			// after checking the local membership with its operator.
			ids, err := a.tx.centerClients()
			if err != nil {
				return nil, err
			}
			if !slices.Contains(ids, id) || change.Status != "pending" {
				return nil, ErrInvalid
			}
		}
		c.Services[id] = Disposition{change.Status, now}
	default:
		return nil, ErrInvalid
	}
	if err = a.tx.saveCase(c); err != nil {
		return nil, err
	}
	return c, a.tx.Audit(a.actor, account.ID, "deletion-"+change.Status)
}
