package identity

import (
	"maps"
	"time"
)

// Preserve the exact custom publication before replacement or reset. Also
// call this on acceptance so an edition from a pre-archive deployment, or
// from a new history after restore, is archived under the observed version.
func (t *Tx) archive(v TermsView) error {
	if v.DefaultLanguage == "" {
		return nil
	}
	key := Key("edition", v.Version)
	var saved Terms
	found, err := t.Get(key, &saved)
	if err != nil {
		return err
	}
	if !found {
		return t.Create(key, v.Terms, time.Time{})
	}
	if saved.DefaultLanguage != v.DefaultLanguage || !maps.Equal(saved.Texts, v.Texts) {
		return ErrUnavailable
	}
	return nil
}

type AcceptedEdition struct {
	Decision Acceptance `json:"decision"`
	Edition  Terms      `json:"edition"`
}

// A known publication version alone never authorizes a historical read.
func (t *Tx) AcceptedTerms(raw, account, version string) (AcceptedEdition, error) {
	var out AcceptedEdition
	_, a, err := t.s.Session(t, raw)
	if err != nil {
		return out, err
	}
	if account != AccountRef(a.ID) {
		return out, ErrUnauthorized
	}
	if len(version) != len(Key(termsKey, "")) {
		return out, ErrInvalid
	}
	found, err := t.Get(Key("decision", a.ID, version), &out.Decision)
	if err != nil {
		return out, err
	}
	if !found || out.Decision.Version != version {
		return out, ErrInvalid
	}
	found, err = t.Get(Key("edition", version), &out.Edition)
	if err != nil {
		return out, err
	}
	body := out.Edition.Texts[out.Decision.Language]
	if !found || !out.Edition.valid() || body == "" || Digest([]byte(body)) != out.Decision.Digest {
		return out, ErrUnavailable
	}
	return out, nil
}

// Delete the account-specific head at the deletion cut. Each later sweep
// retires one bounded batch of decision records. The shared edition has no
// account information and remains readable to its other accepting users.
type decisionPurge struct{ Account, Version string }

func (t *Tx) retireDecisions(id string) error {
	var head []Acceptance
	key := Key("accepted", id)
	if _, err := t.Get(key, &head); err != nil {
		return err
	}
	if len(head) > 0 {
		job := decisionPurge{id, head[len(head)-1].Version}
		if err := t.Create(Key("termspurge", id), job, t.s.Now()); err != nil {
			return err
		}
	}
	return t.Delete(key)
}

func (t *Tx) purgeDecisions(key string) error {
	var job decisionPurge
	found, err := t.Get(key, &job)
	if err != nil {
		return err
	}
	if !found || job.Account == "" || key != Key("termspurge", job.Account) || job.Version == "" {
		return ErrUnavailable
	}
	var tombstone Account
	found, err = t.Get(AccountRef(job.Account), &tombstone)
	if err != nil {
		return err
	}
	if !found || tombstone.ID != job.Account || tombstone.Status != "" {
		return ErrUnavailable
	}
	for i := 0; i < 20 && job.Version != ""; i++ {
		k := Key("decision", job.Account, job.Version)
		var entry Acceptance
		ok, e := t.Get(k, &entry)
		if e != nil {
			return e
		}
		if !ok || entry.Version != job.Version {
			return ErrUnavailable
		}
		if e = t.Delete(k); e != nil {
			return e
		}
		job.Version = entry.Previous
	}
	if job.Version == "" {
		err = t.Delete(key)
	} else {
		err = t.Put(key, job, t.s.Now())
	}
	if err != nil {
		return err
	}
	return t.Commit()
}
