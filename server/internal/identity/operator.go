package identity

import (
	"context"
	"strings"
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
				tx.Before(tx.ops[k].Expires)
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
			if err = setupOpen(tx); err != nil {
				return out, err
			}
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
			r.Email = email
		}
	}
	if r.Action != "bootstrap" {
		ok, e := tx.Get(Key("account", r.Account), &a)
		if e != nil {
			return out, e
		}
		if !ok || (r.Action == "lookup" && a.Email != r.Email) || a.ID != r.Account || a.Status == "" || a.Status == "pending" {
			return out, ErrInvalid
		}
	}
	out.ID = a.ID
	switch r.Action {
	case "bootstrap", "lookup":
	case "recover-admin", "recover-protected":
		purpose := a.recoveryPurpose()
		if r.Action != "recover-"+purpose || a.Status != "active" {
			return out, ErrUnauthorized
		}
		out.Grant, err = s.issue(tx, "grant", grant{Purpose: purpose, Account: a.ID, Revision: a.Revision, Expires: s.Now().Add(s.GrantTTL)})
	case "suspend", "reinstate", "delete":
		err = s.changeStatus(tx, &a, r.Action)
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
