package whistle

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/worker/internal/config"
	pb "github.com/anaregdesign/whistle/pb/whistle/v1"
	"google.golang.org/protobuf/proto"
)

func testConfig() config.Whistle {
	cfg := config.Whistle{Namespace: "flint", Routes: make(map[string]string)}
	for _, name := range []string{"mail.auth", "mail.notification", "events", "purge", "reconcile"} {
		cfg.Routes[name] = name + "-push"
	}
	return cfg
}

func client() *Client {
	return &Client{codec: newCodec(make([]byte, 32), "https://issuer.example", "history-one"), config: testConfig()}
}

func job(kind string) identity.JobRef {
	now := time.Now().UTC().Truncate(time.Millisecond)
	ref := identity.JobRef{Key: identity.Key(kind, "sensitive@example.com"), History: "history-one", DueAt: now.Add(-time.Minute)}
	if kind == "mail" || kind == "event" {
		ref.Deadline = now.Add(2 * time.Minute)
	}
	return ref
}

func TestImmutableReference(t *testing.T) {
	c := client()
	for kind, name := range map[string]string{"mail": "mail.notification", "event": "events", "purge": "purge", "termspurge": "purge"} {
		t.Run(kind, func(t *testing.T) {
			ref := job(kind)
			ref.DueAt = ref.DueAt.Add(time.Nanosecond)
			if !ref.Deadline.IsZero() {
				ref.Deadline = ref.Deadline.Add(time.Nanosecond)
			}
			m, err := c.message(ref)
			if err != nil || m.Topic != topic(name) || !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$`).MatchString(m.Id) || bytes.Contains(m.Data, []byte("@")) || bytes.Contains(m.Data, []byte(ref.History)) {
				t.Fatalf("invalid publication: %v, %v", m, err)
			}
			fields := `{"key":"` + ref.Key + `","scope":"` + c.scope + `"`
			if m.Type != "flint.job.v2" || string(m.Data) != fields+"}" {
				t.Fatal("ordinary jobs must carry only key and scope")
			}
			copy, err := c.message(ref)
			if err != nil || !proto.Equal(copy, m) {
				t.Fatal("non-deterministic retry")
			}
			want := ref
			want.DueAt = want.DueAt.Truncate(time.Millisecond).Add(time.Millisecond)
			want.Deadline = want.Deadline.Truncate(time.Millisecond)
			got, current, err := c.parseJob(m)
			if got != want || !current || err != nil {
				t.Fatalf("projection %+v %v %v, want %+v", got, current, err, want)
			}
			if kind == "mail" {
				ref.AuthMail = true
			} else {
				ref.Step++
			}
			next, err := c.message(ref)
			if err != nil || next.Id == m.Id {
				t.Fatal("new class or step reused producer key")
			}
			if kind == "mail" {
				if next.Topic != topic("mail.auth") || !bytes.Equal(m.Data, next.Data) {
					t.Fatal("wrong mail route or mutable job data")
				}
				m.Topic = next.Topic
				if _, _, err := c.parseJob(m); err == nil {
					t.Fatal("changed topic without updating authenticated producer key")
				}
			} else {
				if string(next.Data) != fields+`,"step":1}` {
					t.Fatal("missing or malformed continuation step")
				}
				ref.AuthMail = true
				if _, err := c.message(ref); err == nil {
					t.Fatal("sent a non-mail job to mail.auth")
				}
			}
		})
	}
	for _, mutate := range []func(*identity.JobRef){
		func(r *identity.JobRef) { r.Key = "purge-secret" },
		func(r *identity.JobRef) { r.Key = identity.Key("arbitrary", "key") },
		func(r *identity.JobRef) { r.History = "other" },
		func(r *identity.JobRef) { r.Step = 1 },
		func(r *identity.JobRef) { r.DueAt = r.Deadline.Add(-time.Nanosecond) },
		func(r *identity.JobRef) { r.Deadline = time.Time{} },
		func(r *identity.JobRef) { r.Key = identity.Key("purge", "key") },
	} {
		ref := job("mail")
		mutate(&ref)
		if _, err := c.message(ref); err == nil {
			t.Fatalf("invalid ref %+v", ref)
		}
	}
}

// Cover Flint.Push.boundary_examples at the production wire boundary.
func TestPositiveDispatchWindow(t *testing.T) {
	c := client()
	for _, tc := range []struct {
		dueNs, stopNs, firstMs, endMs int64
	}{
		{0, 1000000, 0, 0},
		{0, 0, 0, 0},
		{1, 2000000, 1, 2},
		{1, 0, 1, 0},
		{1, 1999999, 0, 0},
		{1000000, 1000000, 0, 0},
		{1000001, 3000001, 2, 3},
		{-1, 2000000, 0, 0},
	} {
		ref := job("purge")
		if tc.stopNs != 0 {
			ref = job("mail")
			ref.Deadline = time.Unix(0, tc.stopNs)
		}
		ref.DueAt = time.Unix(0, tc.dueNs)
		m, err := c.message(ref)
		if tc.firstMs == 0 {
			if err != identity.ErrInvalid {
				t.Fatalf("accepted empty or nonpositive dispatch %+v", tc)
			}
		} else if err != nil || m.NotBefore != tc.firstMs || m.ExpiresAt != tc.endMs {
			t.Fatalf("window %+v: %v %v", tc, m, err)
		}
	}
	ref := job("purge")
	ref.Deadline = time.Unix(0, 1)
	if _, err := c.message(ref); err != identity.ErrInvalid {
		t.Fatal("rounded a real deadline to the no-expiry sentinel")
	}
}

type fakeRunner struct {
	jobs, scans int
	fresh       int
	ref         identity.JobRef
	end         time.Time
	more        bool
	err         error
}

func (f *fakeRunner) RunJob(ctx context.Context, ref identity.JobRef, _ identity.Sender) error {
	f.jobs++
	f.ref = ref
	f.end, _ = ctx.Deadline()
	return f.err
}
func (f *fakeRunner) ReconcileSince(ctx context.Context, _ identity.Publisher, since time.Time) (bool, error) {
	if !since.IsZero() {
		f.fresh++
	}
	f.scans++
	f.end, _ = ctx.Deadline()
	return f.more, f.err
}

func request(t *testing.T, name string, d *pb.Delivery) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/push/"+name, bytes.NewReader(wire(t, d)))
	r.Header.Set("Authorization", "Bearer "+name+"-push")
	r.Header.Set("Content-Type", "application/json")
	return r
}

func serve(t *testing.T, h http.Handler, r *http.Request, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Body.Len() != 0 {
		t.Fatalf("response %d, body %q, expected %d", w.Code, w.Body.String(), want)
	}
}

type forbiddenBody struct{}

func (forbiddenBody) Read([]byte) (int, error) { panic("read before authorization") }
func (forbiddenBody) Close() error             { return nil }

func TestPushAuthenticationBeforeRead(t *testing.T) {
	c := client()
	h := c.Handler(nil, nil)
	for _, test := range []struct {
		want int
		edit func(*http.Request)
	}{
		{404, func(r *http.Request) { r.URL.Path = "/push/unknown" }},
		{404, func(r *http.Request) { r.URL.RawPath = "/push/%6dail.notification" }},
		{404, func(r *http.Request) { r.URL.RawQuery = "token=secret" }},
		{405, func(r *http.Request) { r.Method = "GET" }},
		{401, func(r *http.Request) { r.Header.Del("Authorization"); r.Header.Set("X-Forwarded-User", "trusted") }},
		{401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer events-push") }},
		{401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer mail.auth-push") }},
		{404, func(r *http.Request) { r.URL.Path = "/push/mail" }},
		{401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer mail.notification-publish") }},
		{401, func(r *http.Request) { r.Header.Add("Authorization", "Bearer mail.notification-push") }},
		{415, func(r *http.Request) { r.Header.Add("Content-Type", "application/json") }},
		{415, func(r *http.Request) { r.Header.Del("Content-Type") }},
	} {
		r := request(t, "mail.notification", &pb.Delivery{})
		r.Body = forbiddenBody{}
		test.edit(r)
		serve(t, h, r, test.want)
	}
}

func TestPushOutcomeAndDeadline(t *testing.T) {
	c := client()
	ref := job("mail")
	m, err := c.message(ref)
	if err != nil {
		t.Fatal(err)
	}
	d := envelope(m)
	ref.PublicationID, ref.DeliveryID = d.PublicationId, d.DeliveryId
	ref.Cycle, ref.Attempt = d.Cycle, d.Attempt
	f := &fakeRunner{}
	h := c.Handler(f, nil)
	serve(t, h, request(t, "mail.notification", d), 204)
	if f.jobs != 1 || f.ref != ref || !f.end.Equal(time.UnixMilli(d.PushDeadline).Add(-250*time.Millisecond)) {
		t.Fatalf("job %+v", f)
	}
	redrive(d)
	d.DeliveryId = "redrive-delivery"
	ref.DeliveryID = d.DeliveryId
	ref.Cycle, ref.Attempt = d.Cycle, d.Attempt
	parent := time.Now().Add(6 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), parent)
	defer cancel()
	serve(t, h, request(t, "mail.notification", d).WithContext(ctx), 204)
	if f.jobs != 2 || f.ref != ref || !f.end.Equal(parent.Add(-250*time.Millisecond)) {
		t.Fatal("redrive or parent deadline")
	}
	cancel()
	serve(t, h, request(t, "mail.notification", d).WithContext(ctx), 503)
	if f.jobs != 2 {
		t.Fatal("canceled request reached storage")
	}
	f.err = identity.ErrInvalid
	serve(t, h, request(t, "mail.notification", d), 400)
	for _, failure := range []error{identity.ErrUnknown, identity.ErrUnavailable, identity.ErrConflict} {
		f.err = failure
		serve(t, h, request(t, "mail.notification", d), 503)
	}
	f.err = nil
	c.config.TrustedIngress = true
	d.PushDeadline = d.Deadline
	r := request(t, "mail.notification", d)
	r.Header.Del("Authorization")
	before := time.Now()
	serve(t, h, r, 204)
	if !f.end.After(before.Add(19749*time.Millisecond)) || f.end.After(time.Now().Add(19750*time.Millisecond)) {
		t.Fatal("request limit")
	}
}

func TestAuthMailRoute(t *testing.T) {
	c := client()
	f := &fakeRunner{}
	h := c.Handler(f, nil)
	ref := job("mail")
	ref.AuthMail = true
	m, err := c.message(ref)
	if err != nil {
		t.Fatal(err)
	}
	d := envelope(m)
	ref.PublicationID, ref.DeliveryID = d.PublicationId, d.DeliveryId
	ref.Cycle, ref.Attempt = d.Cycle, d.Attempt
	serve(t, h, request(t, "mail.auth", d), 204)
	serve(t, h, request(t, "mail.notification", d), 400)
	d.Message.Topic, d.Subscription = topic("mail.notification"), subscription("mail.notification")
	serve(t, h, request(t, "mail.notification", d), 400)
	if f.jobs != 1 || f.ref != ref {
		t.Fatalf("wrong mail delivery: %+v", f)
	}
}

func TestPushRejectsForgedJobsAndSkipsOldHistory(t *testing.T) {
	c := client()
	h := c.Handler(nil, nil)
	ref := job("mail")
	m, _ := c.message(ref)
	serve(t, h, request(t, "events", envelope(m)), 400)
	serve(t, h, request(t, "mail.notification", &pb.Delivery{}), 400)
	for _, edit := range []func(*pb.Delivery){
		func(d *pb.Delivery) { d.Subscription = "flint.purge.worker" },
		func(d *pb.Delivery) { d.Message.Id = "unknown" },
		func(d *pb.Delivery) { d.Message.Type = "flint.job.v1" },
		func(d *pb.Delivery) { d.Message.NotBefore-- },
		func(d *pb.Delivery) { d.Message.ExpiresAt++ },
		func(d *pb.Delivery) { d.Message.ContentType = "text/plain" },
		func(d *pb.Delivery) {
			d.Message.Data = bytes.ReplaceAll(d.Message.Data, []byte(ref.Key), []byte(identity.Key("mail", "other")))
		},
		func(d *pb.Delivery) { d.Message.Data = append(d.Message.Data, ' ') },
		func(d *pb.Delivery) {
			d.Message.Data = bytes.ReplaceAll(d.Message.Data, []byte(c.scope), []byte(identity.Digest(nil)))
		},
	} {
		d := envelope(proto.CloneOf(m))
		edit(d)
		serve(t, h, request(t, "mail.notification", d), 400)
	}
	d := envelope(m)
	d.PushDeadline = time.Now().Add(-time.Second).UnixMilli()
	serve(t, h, request(t, "mail.notification", d), 503)
	ref.DueAt = time.Now().Add(5 * time.Second)
	early, _ := c.message(ref)
	serve(t, h, request(t, "mail.notification", envelope(early)), 503)
	restored := newCodec(c.key, "https://issuer.example", "history-two")
	c.codec = restored
	serve(t, h, request(t, "mail.notification", envelope(m)), 204)
}

func TestNamespacePrecedesDelivery(t *testing.T) {
	c := client()
	d := envelope(&pb.Message{Topic: "flint.mail.notification", Id: "rejected", Data: []byte("{}")})
	d.Namespace = "preview"
	serve(t, c.Handler(nil, nil), request(t, "mail.notification", d), 400)
}
