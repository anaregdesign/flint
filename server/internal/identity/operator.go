package identity

import (
	"context"
	"strings"
	"time"
)

// The operator channel requires independent authorization and a verified
// mailbox before provisioning. A normal session never carries this capability.
type OperatorRequest struct {
	Action  string `json:"action"`
	Account string `json:"account"`
	Email   string `json:"email"`
}
type OperatorResult struct {
	ID     string       `json:"id,omitempty"`
	Grant  string       `json:"grant,omitempty"`
	Status string       `json:"status,omitempty"`
	Events []AuditEvent `json:"events,omitempty"`
}

func (s *Service) Operator(ctx context.Context, r OperatorRequest) (OperatorResult, error) {
	var out OperatorResult
	tx := s.Begin(ctx)
	if r.Action == "audit" {
		reader, ok := s.Store.(AuditReader)
		if !ok {
			return out, ErrUnavailable
		}
		keys, err := reader.AuditKeys(ctx, s.Now(), 20)
		if err != nil {
			return out, err
		}
		for _, k := range keys {
			if !strings.HasPrefix(k, "audit-") {
				return out, ErrInvalid
			}
			var event AuditEvent
			ok, err = tx.Get(k, &event)
			if err != nil {
				return out, err
			}
			if ok && s.Now().Before(tx.ops[k].Expires) {
				out.Events = append(out.Events, event)
			}
		}
		return out, tx.Commit()
	}
	var a Account
	var err error
	if r.Action == "bootstrap" || r.Action == "lookup" {
		email, e := address(r.Email)
		if e != nil {
			return out, e
		}
		var owner string
		held, e := tx.Get(s.privateKey("email", email), &owner)
		if e != nil {
			return out, e
		}
		if r.Action == "bootstrap" {
			if held {
				return out, ErrConflict
			}
			expiry := s.Now().Add(s.GrantTTL)
			pending, e := s.pending(tx, email, true, expiry)
			if e != nil {
				return out, e
			}
			a = *pending
			out.Grant, err = s.issue(tx, "grant", grant{Purpose: "bootstrap", Account: a.ID, Revision: a.Revision, Expires: expiry})
			if err != nil {
				return OperatorResult{}, err
			}
		} else {
			if !held {
				return out, ErrInvalid
			}
			r.Account = owner
		}
	}
	if r.Action != "bootstrap" {
		ok, e := tx.Get(Key("account", r.Account), &a)
		if e != nil {
			return out, e
		}
		if !ok || a.ID != r.Account || a.Status == "" || a.Status == "pending" {
			return out, ErrInvalid
		}
	}
	out.ID = a.ID
	switch r.Action {
	case "bootstrap", "lookup":
	case "recover-admin":
		if !a.Admin || a.Status != "active" {
			return out, ErrUnauthorized
		}
		out.Grant, err = s.issue(tx, "grant", grant{Purpose: "admin", Account: a.ID, Revision: a.Revision, Expires: s.Now().Add(s.GrantTTL)})
	case "suspend", "reinstate":
		if r.Action == "suspend" {
			if a.Status != "active" || a.Epoch == ^uint64(0) {
				return out, ErrInvalid
			}
			a.Status = "suspended"
			a.Epoch++
		} else {
			if a.Status != "suspended" {
				return out, ErrInvalid
			}
			a.Status = "active"
		}
		err = s.save(tx, &a, "")
	case "delete":
		if err = s.releaseAddress(tx, &a); err != nil {
			return out, err
		}
		key := Key("profile", a.ID)
		if _, err = tx.Get(key, nil); err != nil {
			return out, err
		}
		if err = tx.Delete(key); err != nil {
			return out, err
		}
		// Credential material lives only on the account. Permanent reservations
		// and the immutable subject ledger have independent keys.
		a = Account{ID: a.ID}
		if err = tx.Put(Key("account", a.ID), a, time.Time{}); err != nil {
			return out, err
		}
		err = tx.Create(Key("purge", a.ID), purgeJob{Account: a.ID}, s.Now())
	default:
		return out, ErrInvalid
	}
	if err != nil {
		return OperatorResult{}, err
	}
	out.Status = a.Status
	if err = tx.Audit("operator", a.ID, r.Action); err != nil {
		return OperatorResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return OperatorResult{}, err
	}
	return out, nil
}
