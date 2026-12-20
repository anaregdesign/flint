package whistle

import (
	"context"
	"crypto/tls"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/worker/internal/config"
	pb "github.com/anaregdesign/flint/worker/internal/pb/whistle/v1"
	rpc "github.com/anaregdesign/flint/worker/internal/pb/whistle/v1/whistlev1connect"
)

const maxBytes = 512 << 10

type Client struct {
	codec
	config  config.Whistle
	service rpc.WhistleServiceClient
}

func New(c config.Whistle, dataKey []byte, issuer, history string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{RootCAs: c.Roots, MinVersion: tls.VersionTLS12}
	httpClient := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{
		codec: newCodec(dataKey, issuer, history), config: c,
		service: rpc.NewWhistleServiceClient(httpClient, c.URL, connect.WithReadMaxBytes(maxBytes), connect.WithSendMaxBytes(maxBytes)),
	}
}

func call[Req, Res any](ctx context.Context, c *Client, m *pb.Message, method func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), input *Req) (*Res, error) {
	token := c.config.Routes[strings.TrimPrefix(m.Topic, "flint.")].Publish
	if token == "" {
		return nil, identity.ErrInvalid
	}
	req := connect.NewRequest(input)
	req.Header().Set("Authorization", "Bearer "+token)
	res, err := method(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func receipt(m *pb.Message, p *pb.PublishResponse) (string, error) {
	if p.Topic != m.Topic || p.Id != m.Id || !opaqueID.MatchString(p.PublicationId) {
		return "", identity.ErrInvalid
	}
	return p.PublicationId, nil
}

func (c *Client) publish(ctx context.Context, m *pb.Message) (string, error) {
	res, err := call(ctx, c, m, c.service.Publish, &pb.PublishRequest{Message: m})
	if err != nil {
		if connect.CodeOf(err) == connect.CodeAlreadyExists {
			return "", identity.ErrInvalid
		}
		return "", identity.ErrUnavailable
	}
	return receipt(m, res)
}

func (c *Client) Publish(ctx context.Context, ref identity.JobRef) (string, error) {
	m, err := c.message(ref)
	if err != nil {
		return "", err
	}
	return c.publish(ctx, m)
}

func (c *Client) Lookup(ctx context.Context, ref identity.JobRef) (string, error) {
	m, err := c.message(ref)
	if err != nil {
		return "", err
	}
	res, err := call(ctx, c, m, c.service.LookupPublish, &pb.LookupPublishRequest{Topic: m.Topic, Id: m.Id})
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return "", nil
		}
		return "", identity.ErrUnavailable
	}
	if !res.Duplicate {
		return "", identity.ErrInvalid
	}
	return receipt(m, res)
}

func (c *Client) Status(ctx context.Context, ref identity.JobRef, id string) (identity.DeliveryStatus, error) {
	m, err := c.message(ref)
	if err != nil || !opaqueID.MatchString(id) {
		return 0, identity.ErrInvalid
	}
	res, err := call(ctx, c, m, c.service.GetEvent, &pb.GetEventRequest{Lookup: &pb.GetEventRequest_PublicationId{PublicationId: id}})
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return identity.DeliveryGone, nil
		}
		return 0, identity.ErrUnavailable
	}
	if res.PublicationId != id || res.Topic != m.Topic || res.Id != m.Id || res.NotBefore != m.NotBefore || res.ExpiresAt != m.ExpiresAt ||
		len(res.Subscriptions) != 1 || res.Subscriptions[0].GetSubscription() != m.Topic+".worker" {
		return 0, identity.ErrInvalid
	}
	switch res.Subscriptions[0].State {
	case pb.State_STATE_SCHEDULED, pb.State_STATE_AWAITING_RELAY, pb.State_STATE_READY, pb.State_STATE_ACTIVE, pb.State_STATE_RETRY_WAITING, pb.State_STATE_REDRIVE_QUEUED:
		return identity.DeliveryPending, nil
	case pb.State_STATE_DEAD_LETTERED:
		return identity.DeliveryDead, nil
	case pb.State_STATE_ACKNOWLEDGED:
		return identity.DeliveryDone, nil
	case pb.State_STATE_CANCELED, pb.State_STATE_EXPIRED, pb.State_STATE_DISCARDED, pb.State_STATE_TTL_EXPIRED:
		return identity.DeliveryGone, nil
	}
	return 0, identity.ErrInvalid
}
