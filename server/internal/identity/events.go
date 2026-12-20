package identity

import (
	"context"
	"sort"
	"time"
)

// Only registrations which opted into delivery at exchange can receive
// notifications. Keep references to endpoints, never arbitrary URLs from jobs.
type EventRoute struct{ EventsURI, BackchannelLogoutURI string }
type EventDispatcher interface {
	EventRoutes(*Tx) (map[string]EventRoute, error)
	Deliver(context.Context, Notice, string) error
}
type subscriber struct{ Client, Subject, Events, Logout string }
type Notice struct {
	ID, History, Kind string
	At, Deadline      time.Time
	Targets           []subscriber
	Logout            bool
}

func (n Notice) Recipient() (string, string) {
	return n.Targets[0].Client, n.Targets[0].Subject
}
func routeHash(u string) string {
	if u == "" {
		return ""
	}
	return Digest([]byte(u))
}

func (tx *Tx) Subscribe(account, client, subject, events, logout string) error {
	if account == "" || client == "" || subject == "" {
		return ErrInvalid
	}
	key := Key("subscriptions", account)
	var subs map[string]subscriber
	found, err := tx.Get(key, &subs)
	if err != nil {
		return err
	}
	if !found {
		subs = map[string]subscriber{}
	}
	if subs == nil {
		return ErrUnavailable
	}
	if events == "" && logout == "" {
		if _, ok := subs[client]; !ok {
			return nil
		}
		delete(subs, client)
	} else {
		next := subscriber{client, subject, routeHash(events), routeHash(logout)}
		if subs[client] == next {
			return nil
		}
		subs[client] = next
	}
	return tx.Put(key, subs, time.Time{})
}

func endsSessions(kind string) bool {
	switch kind {
	case "session.revoked", "account.deleted", "account.recovered", "account.suspended", "connection.disconnected":
		return true
	}
	return false
}

func (tx *Tx) AccountEvent(account, kind string) error { return tx.ClientEvent(account, "", kind) }

func (tx *Tx) ClientEvent(account, client, kind string) error {
	key := Key("subscriptions", account)
	var subs map[string]subscriber
	found, err := tx.Get(key, &subs)
	if err != nil || !found {
		return err
	}
	var ids []string
	for id := range subs {
		if client == "" || id == client {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	logout := endsSessions(kind)
	now := tx.s.Now().UTC()
	n := Notice{ID: Random(), History: tx.s.History, At: now, Deadline: now.Add(tx.s.NotificationTTL), Kind: kind}
	for _, id := range ids {
		sub := subs[id]
		if sub.Events != "" || logout && sub.Logout != "" {
			n.Targets = append(n.Targets, sub)
		}
	}
	if len(n.Targets) > 0 {
		if err := tx.Create(Key("event", n.ID), n, now); err != nil {
			return err
		}
	}
	if kind == "account.deleted" {
		return tx.Delete(key)
	}
	if kind == "connection.disconnected" {
		delete(subs, client)
		return tx.Put(key, subs, time.Time{})
	}
	return nil
}

func (s *Service) dispatch(ctx context.Context, tx *Tx, key string) error {
	var n Notice
	if _, err := tx.Get(key, &n); err != nil {
		return err
	}
	if n.History != s.History || !s.Now().Before(n.Deadline) || len(n.Targets) == 0 {
		return s.discard(tx, key)
	}
	if s.Events == nil {
		return ErrUnavailable
	}
	tx.Before(n.Deadline)
	// Split once into isolated jobs so an unavailable RP cannot block others.
	if len(n.Targets) > 1 {
		for count := 0; count < 20 && len(n.Targets) > 1; count++ {
			item := n
			item.Targets = n.Targets[:1]
			n.Targets = n.Targets[1:]
			item.ID = Random()
			if err := tx.Create(Key("event", item.ID), item, s.Now()); err != nil {
				return err
			}
		}
		if err := tx.Put(key, n, s.Now()); err != nil {
			return err
		}
		return tx.Commit()
	}
	sub := n.Targets[0]
	routes, err := s.Events.EventRoutes(tx)
	if err != nil {
		return err
	}
	route := routes[sub.Client]
	if !n.Logout && sub.Logout != "" && endsSessions(n.Kind) {
		n.Logout = true
		if sub.Events != "" {
			other := n
			other.ID = Random()
			other.Logout = false
			other.Targets = []subscriber{{Client: sub.Client, Subject: sub.Subject, Events: sub.Events}}
			if err := tx.Create(Key("event", other.ID), other, s.Now()); err != nil {
				return err
			}
		}
	}
	uri, want := route.EventsURI, sub.Events
	if n.Logout {
		uri, want = route.BackchannelLogoutURI, sub.Logout
	}
	if uri == "" || routeHash(uri) != want {
		if err := tx.Delete(key); err != nil {
			return err
		}
		return tx.Commit()
	}
	// Never hold a database transaction while contacting another service.
	if err := tx.Put(key, n, s.Now().Add(s.RetryInterval)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	err = s.Events.Deliver(ctx, n, uri)
	if s.OnEvent != nil {
		s.OnEvent(err == nil)
	}
	if err != nil {
		return err
	}
	done := s.Begin(ctx)
	var current Notice
	ok, err := done.Get(key, &current)
	if err != nil || !ok || current.ID != n.ID {
		return err
	}
	return s.discard(done, key)
}

func (s *Service) ObserveProtocol(client, stage string, ok bool, start time.Time) {
	if s.OnProtocol != nil {
		s.OnProtocol(client, stage, ok, time.Since(start))
	}
}
