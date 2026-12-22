package whistle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/commandwire"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
	"github.com/anaregdesign/flint/worker/internal/config"
	pb "github.com/anaregdesign/whistle/pb/whistle/v1"
	"google.golang.org/protobuf/proto"
)

func testConfig() config.Whistle {
	cfg := config.Whistle{Namespace: "flint", Routes: make(map[string]string)}
	for _, name := range []string{"mail.auth", "mail.notification", "events", "purge"} {
		cfg.Routes[name] = name + "-push"
	}
	return cfg
}

func request(t *testing.T, name string, d *pb.Delivery) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/push/"+name, bytes.NewReader(wire(t, d)))
	r.Header.Set("Authorization", "Bearer "+name+"-push")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Whistle-Progress", "0")
	return r
}

func serve(t *testing.T, h http.Handler, r *http.Request, want int) http.Header {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Body.Len() != 0 {
		t.Fatalf("response %d, body %q, expected %d", w.Code, w.Body.String(), want)
	}
	return w.Header()
}

type forbiddenBody struct{}

func (forbiddenBody) Read([]byte) (int, error) { panic("read before authorization") }
func (forbiddenBody) Close() error             { return nil }

func TestPushAuthenticationBeforeRead(t *testing.T) {
	h := testHandler(t, nil)
	for _, test := range []struct {
		want int
		edit func(*http.Request)
	}{
		{404, func(r *http.Request) { r.URL.Path = "/push/unknown" }},
		{404, func(r *http.Request) { r.URL.Path = "/push/reconcile" }},
		{404, func(r *http.Request) { r.URL.ForceQuery = true }},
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

const issuer = "https://issuer.example"
const history = "history-one"

func testHandler(t *testing.T, f runner) http.Handler {
	t.Helper()
	h, err := New(testConfig(), make([]byte, 32), issuer, history, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func message(t *testing.T, c identity.Command) *pb.Message {
	t.Helper()
	codec, err := commandwire.New(make([]byte, 32), issuer, history, "flint")
	if err != nil {
		t.Fatal(err)
	}
	body, err := codec.Seal(c)
	if err != nil {
		t.Fatal(err)
	}
	return &pb.Message{Topic: "flint." + c.Route(), Id: c.ID, Data: body, Type: "flint.command.v1", Source: "flint", ContentType: "application/octet-stream"}
}

func eventMessage(t *testing.T) *pb.Message {
	t.Helper()
	return message(t, identity.Command{Issuer: issuer, History: history, ID: identity.Key("operation", "one")})
}

type fakeRunner struct {
	jobs       int
	command    identity.Command
	delivery   identity.CommandDelivery
	end        time.Time
	checkpoint uint64
	complete   bool
	err        error
}

func (f *fakeRunner) RunCommand(ctx context.Context, c identity.Command, d identity.CommandDelivery, _ identity.Sender) (uint64, bool, error) {
	f.jobs++
	f.command, f.delivery = c, d
	f.end, _ = ctx.Deadline()
	return f.checkpoint, f.complete, f.err
}

func TestPushOutcomeAndDeadline(t *testing.T) {
	d := envelope(eventMessage(t))
	f := &fakeRunner{complete: true}
	h := testHandler(t, f)
	serve(t, h, request(t, "events", d), 204)
	if f.jobs != 1 || f.command.ID != d.Message.Id || f.delivery.PublicationID != d.PublicationId || f.delivery.DeliveryID != d.DeliveryId || f.delivery.Attempt != d.Attempt || !f.end.Equal(time.UnixMilli(d.PushDeadline).Add(-250*time.Millisecond)) {
		t.Fatalf("job %+v", f)
	}
	redrive(d)
	d.DeliveryId = "redrive-delivery"
	parent := time.Now().Add(6 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), parent)
	defer cancel()
	serve(t, h, request(t, "events", d).WithContext(ctx), 204)
	if f.jobs != 2 || f.delivery.DeliveryID != d.DeliveryId || f.delivery.Cycle != d.Cycle || f.delivery.Attempt != d.Attempt || !f.end.Equal(parent.Add(-250*time.Millisecond)) {
		t.Fatal("redrive or parent deadline")
	}
	cancel()
	serve(t, h, request(t, "events", d).WithContext(ctx), 503)
	d.PushDeadline = time.Now().Add(-time.Second).UnixMilli()
	serve(t, h, request(t, "events", d), 503)
	if f.jobs != 2 {
		t.Fatal("cancelled or expired request reached storage")
	}
	d.PushDeadline = d.Deadline
	f.err = identity.ErrInvalid
	serve(t, h, request(t, "events", d), 400)
	for _, failure := range []error{identity.ErrUnknown, identity.ErrUnavailable, identity.ErrConflict} {
		f.err = failure
		serve(t, h, request(t, "events", d), 503)
	}
	f.err = nil
	h.(*handler).config.TrustedIngress = true
	r := request(t, "events", d)
	r.Header.Del("Authorization")
	before := time.Now()
	serve(t, h, r, 204)
	if !f.end.After(before.Add(19749*time.Millisecond)) || f.end.After(time.Now().Add(19750*time.Millisecond)) {
		t.Fatal("request limit")
	}
}

func TestPushContinue(t *testing.T) {
	d := envelope(eventMessage(t))
	d.Attempt = 33
	f := &fakeRunner{}
	h := testHandler(t, f)
	for _, invalid := range [][]string{nil, {""}, {"01"}, {"-1"}, {"0", "0"}, {"18446744073709551616"}} {
		r := request(t, "events", d)
		r.Header["Whistle-Progress"] = invalid
		serve(t, h, r, 400)
	}
	if f.jobs != 0 {
		t.Fatal("missing or malformed checkpoint reached worker")
	}
	for _, tc := range []struct {
		checkpoint uint64
		complete   bool
		err        error
		want       int
		header     string
	}{
		{32, false, nil, 503, ""},
		{31, true, nil, 503, ""},
		{33, false, identity.ErrUnknown, 503, ""},
		{33, false, nil, 409, "33"},
		{32, true, nil, 204, ""},
		{33, true, nil, 204, ""},
	} {
		r := request(t, "events", d)
		r.Header.Set("Whistle-Progress", "32")
		f.checkpoint, f.complete, f.err = tc.checkpoint, tc.complete, tc.err
		headers := serve(t, h, r, tc.want)
		if f.delivery.Progress != 32 || f.delivery.Attempt != 33 || headers.Get("Whistle-Continue") != tc.header || len(headers.Values("Whistle-Continue")) > 1 {
			t.Fatalf("bad response for %+v", tc)
		}
	}
}

func TestNamespacePrecedesDelivery(t *testing.T) {
	d := envelope(eventMessage(t))
	d.Namespace = "preview"
	serve(t, testHandler(t, nil), request(t, "events", d), 400)
}

func TestPushRejectsForgedCommands(t *testing.T) {
	h := testHandler(t, nil)
	m := eventMessage(t)
	serve(t, h, request(t, "mail.auth", envelope(m)), 400)
	serve(t, h, request(t, "events", &pb.Delivery{}), 400)
	for _, edit := range []func(*pb.Delivery){
		func(d *pb.Delivery) { d.Subscription = "flint.purge.worker" },
		func(d *pb.Delivery) { d.Message.Id = "unknown" },
		func(d *pb.Delivery) { d.Message.Type = "flint.job.v2" },
		func(d *pb.Delivery) { d.Message.Type = "whistle.tick.v1" },
		func(d *pb.Delivery) { d.Message.Source = "whistle" },
		func(d *pb.Delivery) { d.Message.NotBefore = 1 },
		func(d *pb.Delivery) { d.Message.ExpiresAt = d.Deadline + 1 },
		func(d *pb.Delivery) { d.Message.ContentType = "text/plain" },
		func(d *pb.Delivery) { d.Message.CorrelationId = "unbound" },
		func(d *pb.Delivery) { d.Message.Attributes = map[string]string{"unbound": "x"} },
		func(d *pb.Delivery) { d.Message.Data[0]++ },
		func(d *pb.Delivery) { d.Message.Data = append(d.Message.Data, ' ') },
	} {
		d := envelope(proto.CloneOf(m))
		edit(d)
		serve(t, h, request(t, "events", d), 400)
	}
	// Matching outer route metadata cannot override the sealed channel.
	d := envelope(proto.CloneOf(m))
	d.Subscription, d.Message.Topic = "flint.mail.auth.worker", "flint.mail.auth"
	serve(t, h, request(t, "mail.auth", d), 400)
	for _, scope := range [][3]string{{issuer, "other", "flint"}, {issuer, history, "preview"}, {"https://other.example", history, "flint"}} {
		cfg := testConfig()
		cfg.Namespace = scope[2]
		other, err := New(cfg, make([]byte, 32), scope[0], scope[1], nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := envelope(m)
		d.Namespace = scope[2]
		serve(t, other, request(t, "events", d), 400)
	}
}

type publication struct {
	c      identity.Command
	routes map[string]identity.EventRoute
	sent   map[string]bool
}

func (p *publication) PublishCommand(_ context.Context, c identity.Command) (string, error) {
	p.c = c
	return "", identity.ErrUnknown // broker accepted but the producer lost its reply
}
func (p *publication) EventRoutes(*identity.Tx) (map[string]identity.EventRoute, error) {
	return p.routes, nil
}
func (p *publication) Deliver(_ context.Context, n identity.Notice, uri string) error {
	id, _ := n.Recipient()
	if want := p.routes[id].EventsURI; want == "" || uri != want || p.sent[id] {
		return identity.ErrInvalid
	}
	p.sent[id] = true
	return nil
}

// Exercise the real Tx, encrypted command codec, SDK Push decoder, operation
// store and effect claims. Start a fresh Worker on every HTTP request.
func TestPushAcrossColdStarts(t *testing.T) {
	db := teststore.New()
	p := &publication{routes: map[string]identity.EventRoute{}, sent: map[string]bool{}}
	replica := func() *identity.Service {
		return &identity.Service{Store: db, Issuer: issuer, History: history, Now: time.Now, CommandMode: true, Events: p,
			ReceiptTTL: time.Hour, NotificationTTL: time.Hour, ClientIDsTx: func(*identity.Tx) ([]string, error) { return nil, nil }}
	}
	s := replica()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.BeginBootstrap(ctx, ""))
	must(s.InitAdminCount(ctx))
	must(s.ReconcileJobs(ctx))
	must(s.FinishBootstrap(ctx))
	tx := s.Begin(ctx)
	for i := range 34 {
		id := fmt.Sprintf("client-%02d", i)
		uri := "https://app.example/" + id
		p.routes[id] = identity.EventRoute{EventsURI: uri}
		must(tx.Subscribe("account", id, "subject", uri, ""))
	}
	must(tx.Commit())
	s.Commands = p
	req, _ := s.WithRequest(ctx, "admin", "suspend")
	tx = s.Begin(req)
	must(tx.AccountEvent("account", "account.suspended"))
	if err := tx.Commit(); !errors.Is(err, identity.ErrUnknown) {
		t.Fatal("ambiguous publication", err)
	}
	msg := message(t, p.c)
	send := func(attempt uint32, progress, want int) http.Header {
		t.Helper()
		worker := replica()
		must(worker.OpenReplica(ctx))
		d := envelope(msg)
		d.Attempt, d.DeliveryId = attempt, fmt.Sprint(attempt)
		r := request(t, "events", d)
		r.Header.Set("Whistle-Progress", strconv.Itoa(progress))
		return serve(t, testHandler(t, worker), r, want)
	}
	for i := 1; i <= 33; i++ {
		if send(uint32(i), i-1, 409).Get("Whistle-Continue") != strconv.Itoa(i) || len(p.sent) != i {
			t.Fatalf("checkpoint %d", i)
		}
	}
	send(34, 33, 204)
	send(35, 33, 204) // response loss
	send(36, 35, 503) // progress cannot be rolled back
	if len(p.sent) != 34 {
		t.Fatalf("confirmed %d deliveries", len(p.sent))
	}
}
