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
