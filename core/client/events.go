package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

// Event describes a verified Flint lifecycle or subject-wide logout message.
// Deduplicate by (issuer, ID) in the same transaction as the local effect.
// OccurredAt is zero for logout, which carries only the issuance time.
type Event struct {
	Principal  Principal
	ID         string
	Kind       string
	IssuedAt   time.Time
	OccurredAt time.Time
}

const Logout = "logout"

// VerifyEvent accepts a compact logout_token or application/secevent+jwt
// payload. Require the expected kind for the receiving endpoint. A verified
// event is never an authentication credential.
func (c *Client) VerifyEvent(ctx context.Context, raw string) (Event, error) {
	if c == nil || c.keys == nil || ctx.Err() != nil || len(raw) > 16384 || strings.Count(raw, ".") != 2 ||
		strings.ContainsAny(raw, " \t\r\n") {
		return Event{}, ErrDenied
	}
	segment, _, _ := strings.Cut(raw, ".")
	header, err := base64.RawURLEncoding.Strict().DecodeString(segment)
	var h map[string]string
	if err != nil || json.Unmarshal(header, &h) != nil || len(h) != 3 || h["alg"] != "RS256" || h["kid"] == "" ||
		(h["typ"] != "logout+jwt" && h["typ"] != "secevent+jwt") {
		return Event{}, ErrDenied
	}

	payload, err := c.keys.VerifySignature(ctx, raw)
	if err != nil {
		return Event{}, ErrDenied
	}
	var claims struct {
		Issuer   string                                `json:"iss"`
		Audience string                                `json:"aud"`
		Subject  string                                `json:"sub"`
		ID       string                                `json:"jti"`
		Issued   int64                                 `json:"iat"`
		Occurred *int64                                `json:"toe"`
		Expiry   *int64                                `json:"exp"`
		Events   map[string]map[string]json.RawMessage `json:"events"`
	}
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.DisallowUnknownFields()
	if !json.Valid(payload) || dec.Decode(&claims) != nil || claims.Issuer != c.issuer || claims.Audience != c.config.ClientID ||
		claims.Subject == "" || claims.ID == "" || len(claims.Events) != 1 {
		return Event{}, ErrDenied
	}
	now := time.Now().Unix()
	// Flint signs each delivery attempt anew with the same event ID.
	if claims.Issued > now || claims.Issued <= now-300 {
		return Event{}, ErrDenied
	}
	e := Event{Principal: Principal{claims.Issuer, claims.Subject}, ID: claims.ID, IssuedAt: time.Unix(claims.Issued, 0).UTC()}
	for name, properties := range claims.Events {
		if properties == nil || len(properties) != 0 {
			return Event{}, ErrDenied
		}
		if h["typ"] == "logout+jwt" {
			if name != "http://schemas.openid.net/event/backchannel-logout" || claims.Occurred != nil ||
				claims.Expiry == nil || now >= *claims.Expiry {
				return Event{}, ErrDenied
			}
			e.Kind = Logout
		} else {
			kind, ok := strings.CutPrefix(name, c.issuer+"/events/")
			if !ok || claims.Expiry != nil || claims.Occurred == nil || *claims.Occurred <= 0 || *claims.Occurred > claims.Issued {
				return Event{}, ErrDenied
			}
			switch kind {
			case "session.revoked", "account.deleted", "account.recovered", "account.suspended", "account.reinstated",
				"account.email_changed", "account.deletion_requested", "connection.disconnected", "consent.withdrawn":
				e.Kind = kind
			default:
				return Event{}, ErrDenied
			}
			e.OccurredAt = time.Unix(*claims.Occurred, 0).UTC()
		}
	}
	return e, nil
}
