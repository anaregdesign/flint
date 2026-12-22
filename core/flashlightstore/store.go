// Package flashlightstore maps one issuer's decisions to Flashlight's Document API.
package flashlightstore

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/anaregdesign/flashlight/sdks/go"
	"github.com/anaregdesign/flint/core/config"
	"github.com/anaregdesign/flint/core/identity"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	collection  = "flint"
	expiryIndex = "by_expiry"
	auditIndex  = "by_audit_expiry"
	maxBody     = 256 << 10
	maxMessage  = 4 << 20
)

var validID = regexp.MustCompile(`^[a-zA-Z0-9._~-]{1,256}$`)

type Store struct {
	namespace *sdk.Namespace
	transport *http.Transport
}

var _ identity.Store = (*Store)(nil)

// Open binds all operations, including both index probes, to one namespace.
func Open(ctx context.Context, endpoint, namespace, caFile, certFile, keyFile string) (*Store, error) {
	id, err := config.LoadClientIdentity(caFile, certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return OpenWithIdentity(ctx, endpoint, namespace, id)
}

// OpenWithIdentity uses the exact identity checked against the Worker's
// publisher certificate. Startup never has to reread a rotating client key.
func OpenWithIdentity(ctx context.Context, endpoint, namespace string, id config.ClientIdentity) (*Store, error) {
	if !config.ValidOrigin(endpoint) || !config.ValidNamespace(namespace) || id.URI() == "" {
		return nil, errors.New("invalid Carabiner origin, Flashlight namespace or client identity")
	}
	tr := &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: id.TLS()}
	httpClient := &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	client := sdk.NewClient(httpClient, endpoint,
		connect.WithReadMaxBytes(maxMessage), connect.WithSendMaxBytes(maxMessage))
	s := &Store{namespace: client.Namespace(namespace), transport: tr}
	if _, err := s.Expired(ctx, time.Unix(0, 0), 1); err != nil {
		tr.CloseIdleConnections()
		return nil, errors.New("Flashlight expiry index probe failed")
	}
	if _, err := s.AuditKeys(ctx, time.Unix(0, 0), 1); err != nil {
		tr.CloseIdleConnections()
		return nil, errors.New("Flashlight audit index probe failed")
	}
	return s, nil
}

func (s *Store) Close() error {
	s.transport.CloseIdleConnections()
	return nil
}

// Store opaque bytes losslessly and index
// only the millisecond projection of the exact deadline. Permanent records
// omit both expiry fields and are therefore outside the index.
func encode(c identity.Change) (*sdk.MapValue, error) {
	if base64.RawStdEncoding.EncodedLen(len(c.Data)) > maxBody {
		return nil, identity.ErrInvalid
	}
	fields := map[string]*sdk.Value{
		"data": {Kind: &sdk.Value_StringValue{StringValue: base64.RawStdEncoding.EncodeToString(c.Data)}},
	}
	if !c.Expires.IsZero() {
		expiry := timestamppb.New(c.Expires)
		if !expiry.IsValid() {
			return nil, identity.ErrInvalid
		}
		fields["expires"] = &sdk.Value{Kind: &sdk.Value_TimestampValue{TimestampValue: expiry}}
		fields["expiry_ms"] = &sdk.Value{Kind: &sdk.Value_IntegerValue{IntegerValue: c.Expires.UnixMilli()}}
	}
	if strings.HasPrefix(c.Key, "audit-") {
		if c.Expires.IsZero() {
			return nil, identity.ErrInvalid
		}
		fields["audit_order"] = &sdk.Value{Kind: &sdk.Value_IntegerValue{IntegerValue: -c.Expires.UnixMilli()}}
	}
	body := &sdk.MapValue{Fields: fields}
	if proto.Size(body) > maxBody {
		return nil, identity.ErrInvalid
	}
	return body, nil
}

func decode(doc sdk.Document) (identity.Record, error) {
	payload, ok := doc.Fields["data"].GetKind().(*sdk.Value_StringValue)
	if !ok || doc.UpdateTime.IsZero() {
		return identity.Record{}, identity.ErrUnavailable
	}
	data, err := base64.RawStdEncoding.Strict().DecodeString(payload.StringValue)
	if err != nil {
		return identity.Record{}, identity.ErrUnavailable
	}
	record := identity.Record{Data: data, Version: doc.UpdateTime}
	if len(doc.Fields) == 1 && !strings.HasPrefix(string(doc.Key.ID), "audit-") {
		return record, nil
	}
	record.Expires, err = readExpiry(doc)
	if err != nil {
		return identity.Record{}, err
	}
	return record, nil
}

func readExpiry(doc sdk.Document) (time.Time, error) {
	expiry := doc.Fields["expires"].GetTimestampValue()
	ms, ok := doc.Fields["expiry_ms"].GetKind().(*sdk.Value_IntegerValue)
	if !ok || !expiry.IsValid() || expiry.AsTime().IsZero() ||
		ms.IntegerValue != expiry.AsTime().UnixMilli() {
		return time.Time{}, identity.ErrUnavailable
	}
	if strings.HasPrefix(string(doc.Key.ID), "audit-") {
		order, ok := doc.Fields["audit_order"].GetKind().(*sdk.Value_IntegerValue)
		if !ok || order.IntegerValue != -ms.IntegerValue {
			return time.Time{}, identity.ErrUnavailable
		}
	}
	return expiry.AsTime(), nil
}

func (s *Store) Get(ctx context.Context, id string) (identity.Record, error) {
	if !validID.MatchString(id) {
		return identity.Record{}, identity.ErrInvalid
	}
	key := sdk.Key{Collection: collection, ID: sdk.ID(id)}
	// Get returns NOT_FOUND for both an unregistered namespace and a missing
	// document. BatchGet represents only the latter as a successful result.
	rows, err := s.namespace.BatchGet(ctx, []sdk.Key{key})
	if err != nil || len(rows) != 1 || rows[0].Key != key {
		return identity.Record{}, identity.ErrUnavailable
	}
	if rows[0].Document == nil {
		return identity.Record{}, nil
	}
	return decode(*rows[0].Document)
}

func operation(c identity.Change) (sdk.Operation, error) {
	key := sdk.Key{Collection: collection, ID: sdk.ID(c.Key)}
	guard := sdk.Exists(false)
	if !c.Version.IsZero() {
		if c.Version.Nanosecond()%1000 != 0 || !timestamppb.New(c.Version).IsValid() {
			return sdk.Operation{}, identity.ErrInvalid
		}
		guard = sdk.UpdatedAt(c.Version)
	}
	switch c.Kind {
	case "check":
		return sdk.CheckOperation(key, guard), nil
	case "delete":
		if c.Version.IsZero() {
			return sdk.Operation{}, identity.ErrInvalid
		}
		return sdk.DeleteOperation(key, guard), nil
	case "put":
		body, err := encode(c)
		if err != nil {
			return sdk.Operation{}, err
		}
		op := sdk.TypedPutOperation(key, body, guard)
		if deadline, ok := disposal(c); ok {
			op, err = op.WithTTL(deadline)
			if err != nil {
				return sdk.Operation{}, identity.ErrInvalid
			}
		}
		return op, nil
	default:
		return sdk.Operation{}, identity.ErrInvalid
	}
}

func (s *Store) Apply(ctx context.Context, changes []identity.Change) error {
	if len(changes) < 1 || len(changes) > 32 {
		return identity.ErrInvalid
	}
	seen := make(map[string]bool, len(changes))
	ops := make([]sdk.Operation, len(changes))
	for i, c := range changes {
		if seen[c.Key] || !validID.MatchString(c.Key) {
			return identity.ErrInvalid
		}
		seen[c.Key] = true
		op, err := operation(c)
		if err != nil {
			return err
		}
		ops[i] = op
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Only Flashlight knows the final Hitch transaction size after expansion.
	// One call, including every guard. Never partition or retry this decision.
	_, err := s.namespace.Apply(ctx, ops...)
	outcome := applyError(err)
	if outcome == identity.ErrConflict && connect.CodeOf(err) == connect.CodeNotFound {
		// A failed update-time guard and a removed namespace share this status.
		// Confirm routing with a read, never by repeating the mutation.
		key := sdk.Key{Collection: collection, ID: sdk.ID(changes[0].Key)}
		if _, probeErr := s.namespace.BatchGet(ctx, []sdk.Key{key}, sdk.DocumentMask{}); probeErr != nil {
			return identity.ErrUnavailable
		}
	}
	return outcome
}

func applyError(err error) error {
	if err == nil {
		return nil
	}
	var status *connect.Error
	if !connect.IsWireError(err) || !errors.As(err, &status) {
		return identity.ErrUnknown
	}
	for _, detail := range status.Details() {
		if detail.Type() == string((&sdk.CommitOutcomeUnknown{}).ProtoReflect().Descriptor().FullName()) {
			return identity.ErrUnknown
		}
	}
	switch status.Code() {
	case connect.CodeAlreadyExists, connect.CodeNotFound, connect.CodeAborted:
		return identity.ErrConflict
	case connect.CodeInvalidArgument:
		return identity.ErrInvalid
	case connect.CodeResourceExhausted, connect.CodePermissionDenied, connect.CodeFailedPrecondition:
		return identity.ErrUnavailable
	default:
		return identity.ErrUnknown
	}
}

// Expired discovers candidates only. Callers re-read and guard the current
// record before acting. A short page does not imply the end of a scan.
func (s *Store) Expired(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	return s.keys(ctx, expiryIndex, cutoff, limit)
}

// AuditKeys returns live candidates by descending expiry. With one retention
// interval this is recent-first to the millisecond, with key order for ties.
func (s *Store) AuditKeys(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	return s.keys(ctx, auditIndex, cutoff, limit)
}

func (s *Store) keys(ctx context.Context, index sdk.Index, cutoff time.Time, limit int) ([]string, error) {
	upper := cutoff.UnixMilli()
	if index == auditIndex {
		// Include the current millisecond and filter by the full timestamp below.
		upper = 1 - upper
	}
	query := sdk.Query{
		Collection: collection,
		Index:      index,
		NextRange:  &sdk.Range{Upper: &sdk.Scalar{Value: &sdk.Scalar_IntegerValue{IntegerValue: upper}}},
		Mask:       sdk.DocumentMask{"expiry_ms", "expires", "audit_order"},
	}
	var keys []string
	for len(keys) < limit {
		query.PageSize = uint32(min(100, limit-len(keys)))
		page, err := s.namespace.Query(ctx, query)
		if err != nil || len(page.Documents) > int(query.PageSize) {
			return nil, identity.ErrUnavailable
		}
		for _, doc := range page.Documents {
			expiry, err := readExpiry(doc)
			id := string(doc.Key.ID)
			if err != nil || doc.Key.Collection != collection || !validID.MatchString(id) {
				return nil, identity.ErrUnavailable
			}
			if index == auditIndex {
				if !strings.HasPrefix(id, "audit-") {
					return nil, identity.ErrUnavailable
				}
				if !expiry.After(cutoff) {
					continue
				}
			} else if expiry.UnixMilli() >= upper {
				return nil, identity.ErrUnavailable
			}
			keys = append(keys, id)
		}
		if page.NextPageToken == "" {
			break
		}
		if page.NextPageToken == query.PageToken {
			return nil, identity.ErrUnavailable
		}
		query.PageToken = page.NextPageToken
	}
	return keys, nil
}

// PageKeys discovers a single bounded page. Never use the projection to
// authorize a read. The caller rereads and guards the selected primary rows.
func (s *Store) PageKeys(ctx context.Context, auditAfter time.Time, token string, limit int) ([]string, string, error) {
	if limit < 1 || limit > 100 {
		return nil, "", identity.ErrInvalid
	}
	var page sdk.Page
	var err error
	if auditAfter.IsZero() {
		page, err = s.namespace.List(ctx, collection, uint32(limit), token, sdk.DocumentMask{})
	} else {
		// The exact deadline is checked after reading the primary document.
		upper := &sdk.Scalar{Value: &sdk.Scalar_IntegerValue{IntegerValue: 1 - auditAfter.UnixMilli()}}
		page, err = s.namespace.Query(ctx, sdk.Query{
			Collection: collection, Index: auditIndex, Mask: sdk.DocumentMask{},
			PageSize: uint32(limit), PageToken: token, NextRange: &sdk.Range{Upper: upper},
		})
	}
	if err != nil || len(page.Documents) > limit || (token != "" && token == page.NextPageToken) {
		return nil, "", identity.ErrUnavailable
	}
	keys := make([]string, 0, len(page.Documents))
	for _, doc := range page.Documents {
		id := string(doc.Key.ID)
		if doc.Key.Collection != collection || !validID.MatchString(id) || len(doc.Fields) != 0 ||
			(!auditAfter.IsZero() && !strings.HasPrefix(id, "audit-")) {
			return nil, "", identity.ErrUnavailable
		}
		keys = append(keys, id)
	}
	return keys, page.NextPageToken, nil
}

// DuePage projects only keys. A broken primary payload must not block every
// subsequent candidate. Continuations are scoped to the original cutoff.
func (s *Store) DuePage(ctx context.Context, cutoff time.Time, token string, limit int) ([]string, string, error) {
	if limit < 1 || limit > 100 || cutoff.IsZero() {
		return nil, "", identity.ErrInvalid
	}
	upper := &sdk.Scalar{Value: &sdk.Scalar_IntegerValue{IntegerValue: cutoff.UnixMilli()}}
	page, err := s.namespace.Query(ctx, sdk.Query{Collection: collection, Index: expiryIndex, Mask: sdk.DocumentMask{},
		PageSize: uint32(limit), PageToken: token, NextRange: &sdk.Range{Upper: upper}})
	if token != "" && (connect.CodeOf(err) == connect.CodeInvalidArgument || connect.CodeOf(err) == connect.CodeFailedPrecondition || err == nil && token == page.NextPageToken) {
		return nil, "", identity.ErrContinuation
	}
	if err != nil || len(page.Documents) > limit {
		return nil, "", identity.ErrUnavailable
	}
	ids := make([]string, 0, len(page.Documents))
	for _, doc := range page.Documents {
		id := string(doc.Key.ID)
		if doc.Key.Collection != collection || !validID.MatchString(id) || len(doc.Fields) != 0 {
			return nil, "", identity.ErrUnavailable
		}
		ids = append(ids, id)
	}
	return ids, page.NextPageToken, nil
}
