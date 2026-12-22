package eidos

import (
	"context"
	"iter"
	"net/http"

	"github.com/marrolabs/eidos-sdk/go/internal/gen"
)

// WebhookEndpointsService manages the webhook endpoints of the account and
// their deliveries.
type WebhookEndpointsService struct{ c *Client }

// DeliveryListParams pages the deliveries of an endpoint. Zero values are left out.
type DeliveryListParams struct {
	Limit         int
	StartingAfter string
}

// List returns the account's webhook endpoints. The contract does not page this
// listing: the answer carries every endpoint.
func (s *WebhookEndpointsService) List(ctx context.Context) (*WebhookEndpointList, error) {
	return callJSON[gen.WebhookEndpointList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListWebhookEndpoints(ctx)
	})
}

// Create registers a webhook endpoint. The answer carries its signing value,
// shown only once: keep it out of logs. It is not repeated after a network
// failure; if the answer is lost, List before trying again.
func (s *WebhookEndpointsService) Create(ctx context.Context, req CreateWebhookRequest) (*WebhookEndpointCreated, error) {
	return callJSON[WebhookEndpointCreated](ctx, classUnsafe, http.StatusCreated, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.CreateWebhookEndpoint(ctx, req)
	})
}

// Delete removes a webhook endpoint.
func (s *WebhookEndpointsService) Delete(ctx context.Context, id string) error {
	if err := pathID("id", id); err != nil {
		return err
	}
	return callNoContent(ctx, classRead, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.DeleteWebhookEndpoint(ctx, id)
	})
}

// Test queues a test event to the endpoint. It is not repeated after a network failure.
func (s *WebhookEndpointsService) Test(ctx context.Context, id string) (*WebhookDelivery, error) {
	if err := pathID("id", id); err != nil {
		return nil, err
	}
	return callJSON[WebhookDelivery](ctx, classUnsafe, http.StatusAccepted, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.TestWebhookEndpoint(ctx, id)
	})
}

// Deliveries returns one page of the endpoint's deliveries, newest first.
func (s *WebhookEndpointsService) Deliveries(ctx context.Context, endpointID string, p *DeliveryListParams) (*Page[WebhookDelivery], error) {
	if err := pathID("endpoint_id", endpointID); err != nil {
		return nil, err
	}
	params, err := p.toGen()
	if err != nil {
		return nil, err
	}
	l, err := callJSON[gen.WebhookDeliveryList](ctx, classRead, http.StatusOK, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.ListWebhookDeliveries(ctx, endpointID, params)
	})
	if err != nil {
		return nil, err
	}
	return &Page[WebhookDelivery]{Data: l.Data, HasMore: l.HasMore}, nil
}

// AllDeliveries iterates over every delivery of the endpoint, fetching pages as
// needed. A StartingAfter in p is where the walk begins.
func (s *WebhookEndpointsService) AllDeliveries(ctx context.Context, endpointID string, p *DeliveryListParams) iter.Seq2[WebhookDelivery, error] {
	if err := pathID("endpoint_id", endpointID); err != nil {
		return func(yield func(WebhookDelivery, error) bool) { yield(WebhookDelivery{}, err) }
	}
	var q DeliveryListParams
	if p != nil {
		q = *p
	}
	return paginate(ctx, q.StartingAfter, func(ctx context.Context, after string) (*Page[WebhookDelivery], error) {
		q.StartingAfter = after
		return s.Deliveries(ctx, endpointID, &q)
	}, func(d WebhookDelivery) string { return d.ID })
}

// RetryDelivery queues a new attempt of a delivery. It is not repeated after a
// network failure.
func (s *WebhookEndpointsService) RetryDelivery(ctx context.Context, deliveryID string) (*WebhookDelivery, error) {
	if err := pathID("delivery_id", deliveryID); err != nil {
		return nil, err
	}
	return callJSON[WebhookDelivery](ctx, classUnsafe, http.StatusAccepted, func(ctx context.Context) (*http.Response, error) {
		return s.c.gen.RetryWebhookDelivery(ctx, deliveryID)
	})
}

// toGen builds the generated query. A nil receiver is an empty query.
func (p *DeliveryListParams) toGen() (*gen.ListWebhookDeliveriesParams, error) {
	out := &gen.ListWebhookDeliveriesParams{}
	if p == nil {
		return out, nil
	}
	if err := checkLimit(p.Limit); err != nil {
		return nil, err
	}
	if p.Limit > 0 {
		l := int64(p.Limit)
		out.Limit = &l
	}
	out.StartingAfter = optString(p.StartingAfter)
	return out, nil
}
