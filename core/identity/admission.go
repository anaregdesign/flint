package identity

import (
	"context"
	"errors"
	"time"
)

var ErrSignupPaused = errors.New("new signups are paused")

type sendWindow struct {
	Count int
	End   time.Time
	Next  time.Time
}

func (w *sendWindow) take(now time.Time, limit int, window time.Duration) bool {
	if now.Before(w.Next) {
		return false
	}
	if !now.Before(w.End) {
		w.Count = 0
		w.End = now.Add(window)
	}
	if w.Count >= limit {
		return false
	}
	w.Count++
	return true
}

// Charge requests independently of account existence. A denied request
// changes neither counter. Losing an admission response never sends a link.
func (s *Service) admitLink(ctx context.Context, purpose, email string) (result error) {
	if s.CommandMode && request(ctx) == nil {
		return ErrUnavailable
	}
	if purpose == "signup" && s.SignupPaused {
		return ErrSignupPaused
	}
	pool, limit := "general", s.SendLimit-s.RecoveryReserve
	switch purpose {
	case "recovery":
		pool, limit = "recovery", s.RecoveryReserve
	case "signup", "email":
	default:
		return ErrInvalid
	}
	defer func() {
		if errors.Is(result, ErrLimited) && s.OnLimited != nil {
			s.OnLimited()
		}
	}()
	dest := Key("rate", s.History, "address", pool, s.privateKey("addr", email))
	shared := Key("rate", s.History, "pool", pool)
	if r := request(ctx); r != nil {
		r.charges = append(r.charges, Charge{dest, s.RateLimit, s.RateWindow, s.SendCooldown}, Charge{shared, limit, s.RateWindow, 0})
		return nil
	}
	for range 3 {
		tx := s.Begin(ctx)
		var address, total sendWindow
		if _, err := tx.Get(dest, &address); err != nil {
			return err
		}
		if _, err := tx.Get(shared, &total); err != nil {
			return err
		}
		now := s.Now().UTC()
		if !address.take(now, s.RateLimit, s.RateWindow) || !total.take(now, limit, s.RateWindow) {
			return ErrLimited
		}
		address.Next = now.Add(s.SendCooldown)
		expires := address.End
		if address.Next.After(expires) {
			expires = address.Next
		}
		if err := tx.Put(dest, address, expires); err != nil {
			return err
		}
		if err := tx.Put(shared, total, total.End); err != nil {
			return err
		}
		err := tx.Commit()
		if !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return ErrLimited
}
