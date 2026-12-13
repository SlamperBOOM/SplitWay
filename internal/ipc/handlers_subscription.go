package ipc

import (
	"context"
	"errors"

	"splitway/internal/subscription"
)

// CodeSubscriptionFetchFailed: the subscription URL could not be fetched or decoded.
const CodeSubscriptionFetchFailed = "SUBSCRIPTION_FETCH_FAILED"

// SubscriptionAddParams are the params of subscription.add.
type SubscriptionAddParams struct {
	URL string `json:"url"`
}

// Validate accepts https URLs only (Constitution V: the one URL the service takes from the GUI).
func (p *SubscriptionAddParams) Validate() error {
	_, err := subscription.ValidateURL(p.URL)
	return err
}

// SubscriptionRefreshParams optionally confirms the last reviewed TLS change.
type SubscriptionRefreshParams struct {
	ID          string `json:"id"`
	TLSRevision string `json:"tlsRevision,omitempty"`
}

// Validate requires the subscription ID.
func (p *SubscriptionRefreshParams) Validate() error { return requireID(p.ID) }

// SubscriptionDeleteParams are the params of subscription.delete.
type SubscriptionDeleteParams struct {
	ID             string `json:"id"`
	DeleteProfiles bool   `json:"deleteProfiles"`
}

// Validate requires id.
func (p *SubscriptionDeleteParams) Validate() error { return requireID(p.ID) }

// SubscriptionResult is the result of subscription.add and subscription.refresh.
type SubscriptionResult struct {
	Subscription subscription.Subscription `json:"subscription"`
}

// SubscriptionEvent is the data of subscription.updated: its profiles or details changed.
type SubscriptionEvent struct {
	ID string `json:"id"`
}

// RegisterSubscription registers subscription.add|list|refresh|delete; publish sends
// subscription.updated after each change.
func RegisterSubscription(r *Router, svc *subscription.Service, publish func(event string, data any)) {
	Register(r, "subscription.add", func(ctx context.Context, p SubscriptionAddParams) (SubscriptionResult, error) {
		s, err := svc.Add(ctx, p.URL)
		if err != nil {
			return SubscriptionResult{}, subscriptionErr(err)
		}
		publish("subscription.updated", SubscriptionEvent{ID: s.ID})
		return SubscriptionResult{s}, nil
	})
	Register(r, "subscription.list", func(context.Context, Empty) ([]subscription.Subscription, error) {
		subs, err := svc.List()
		if subs == nil {
			subs = []subscription.Subscription{}
		}
		return subs, err
	})
	Register(r, "subscription.refresh", func(ctx context.Context, p SubscriptionRefreshParams) (SubscriptionResult, error) {
		s, err := svc.RefreshConfirmed(ctx, p.ID, p.TLSRevision)
		if !errors.Is(err, subscription.ErrNotFound) {
			publish("subscription.updated", SubscriptionEvent{ID: p.ID}) // a failure changes lastError
		}
		return SubscriptionResult{s}, subscriptionErr(err)
	})
	Register(r, "subscription.delete", func(_ context.Context, p SubscriptionDeleteParams) (Empty, error) {
		if err := svc.Delete(p.ID, p.DeleteProfiles); err != nil {
			return Empty{}, subscriptionErr(err)
		}
		publish("subscription.updated", SubscriptionEvent{ID: p.ID})
		return Empty{}, nil
	})
}

func subscriptionErr(err error) error {
	var fe *subscription.FetchError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &fe):
		return Errorf(CodeSubscriptionFetchFailed, "%s", fe.Msg)
	case errors.Is(err, subscription.ErrNotFound):
		return Errorf(CodeNotFound, "%s", subscription.ErrNotFound.Error())
	}
	return err // becomes INTERNAL without details
}
