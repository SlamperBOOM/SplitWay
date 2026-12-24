package subscription

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"sync"
	"time"

	"splitway/internal/profile"
	"splitway/internal/store"
)

// ErrNotFound is returned for an unknown subscription id.
var ErrNotFound = errors.New("subscription not found")

// retryAfter is the wait before a failed refresh is tried again.
const retryAfter = time.Hour

const subsDoc, subsVersion = "subscriptions", 1

// Subscription is a stored subscription. The URL is a secret behind URLRef, which callers never
// get back; ProfileIDs is filled in for callers.
type Subscription struct {
	ID             string             `json:"id"`
	Title          string             `json:"title"`
	URLRef         string             `json:"urlRef,omitempty"`
	IntervalHours  int                `json:"intervalHours"`
	LastFetch      time.Time          `json:"lastFetch"`   // last successful refresh
	LastAttempt    time.Time          `json:"lastAttempt"` // last refresh, failed or not
	LastErrorCode  Reason             `json:"lastErrorCode,omitempty"`
	LastError      string             `json:"lastError,omitempty"` // of the last attempt
	TLSChange      *profile.TLSChange `json:"tlsChange,omitempty"`
	Usage          Usage              `json:"usage"`
	Rejected       []Rejected         `json:"rejected,omitempty"`
	PendingRemoval []string           `json:"pendingRemoval,omitempty"` // gone from the list while connected
	ProfileIDs     []string           `json:"profileIds,omitempty"`
}

// Service keeps subscriptions and their profiles.
type Service struct {
	Store     *store.Store
	Secrets   *store.Secrets
	Profiles  *profile.Repo
	Fetch     func(ctx context.Context, url string) ([]byte, http.Header, error)
	Connected func() string // the profile of the live session, "" when disconnected
	Now       func() time.Time
	// Accept is optional. A platform may require stricter transport settings.
	Accept func(profile.Parsed) bool

	mu sync.Mutex // the subscriptions document and the profile changes of a refresh
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s *Service) load() ([]Subscription, error) {
	var subs []Subscription
	_, err := s.Store.Load(subsDoc, subsVersion, &subs)
	return subs, err
}

func (s *Service) save(subs []Subscription) error { return s.Store.Save(subsDoc, subsVersion, subs) }

// List returns the subscriptions with their profile ids, without the URL.
func (s *Service) List() ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err := s.load()
	if err != nil {
		return nil, err
	}
	ps, err := s.Profiles.List()
	if err != nil {
		return nil, err
	}
	for i := range subs {
		subs[i] = public(subs[i], ps)
	}
	return subs, nil
}

func public(sub Subscription, ps []profile.Profile) Subscription {
	sub.URLRef, sub.ProfileIDs = "", nil
	for _, p := range ps {
		if p.SubscriptionID == sub.ID {
			sub.ProfileIDs = append(sub.ProfileIDs, p.ID)
		}
	}
	return sub
}

// Add stores a subscription and fetches it; nothing is kept when the first fetch fails.
func (s *Service) Add(ctx context.Context, rawURL string) (Subscription, error) {
	u, err := ValidateURL(rawURL)
	if err != nil {
		return Subscription{}, err
	}
	ref, err := s.Secrets.Put(map[string]string{"url": u})
	if err != nil {
		return Subscription{}, err
	}
	sub := Subscription{ID: store.NewID(), URLRef: ref, IntervalHours: 24}
	if pu, err := url.Parse(u); err == nil {
		sub.Title = pu.Hostname() // until the provider names it; the path holds the token
	}
	s.mu.Lock()
	subs, err := s.load()
	if err == nil {
		err = s.save(append(subs, sub))
	}
	s.mu.Unlock()
	if err != nil {
		_ = s.Secrets.Delete(ref)
		return Subscription{}, err
	}
	out, err := s.Refresh(ctx, sub.ID)
	if err != nil {
		_ = s.Delete(sub.ID, true)
		return Subscription{}, err
	}
	return out, nil
}

// Refresh fetches a subscription and applies it to its profiles (FR-024): a profile is matched
// by protocol, server, port and secret, so its name, policy and kill switch stay; new links add
// profiles; profiles of links that are gone are removed, the connected one after disconnect.
// A failed fetch changes no profile.
func (s *Service) Refresh(ctx context.Context, id string) (Subscription, error) {
	return s.RefreshConfirmed(ctx, id, "")
}

// RefreshConfirmed permits a single, previously reported TLS change. A changed
// response or a different pending revision needs a fresh review.
func (s *Service) RefreshConfirmed(ctx context.Context, id, approved string) (Subscription, error) {
	s.mu.Lock()
	sub, _, err := s.find(id)
	s.mu.Unlock()
	if err != nil {
		return Subscription{}, err
	}
	secret, err := s.Secrets.Get(sub.URLRef)
	if err != nil {
		return Subscription{}, err
	}
	body, h, err := s.Fetch(ctx, secret["url"])
	var c Content
	var unavailable []profile.Parsed
	if err == nil {
		c, err = Parse(body, h)
	}
	if err == nil && s.Accept != nil {
		usable := make([]profile.Parsed, 0, len(c.Profiles))
		for _, p := range c.Profiles {
			if s.Accept(p) {
				usable = append(usable, p)
			} else {
				unavailable = append(unavailable, p)
				c.Rejected = append(c.Rejected, Rejected{Name: string(p.Protocol), Reason: "unsupported transport or TLS settings"})
			}
		}
		c.Profiles = usable
		if len(usable) == 0 {
			err = &FetchError{Reason: ReasonRejected, Msg: "no supported transport or TLS settings"}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err2 := s.load()
	i := slices.IndexFunc(subs, func(x Subscription) bool { return x.ID == id })
	if err2 != nil || i < 0 { // deleted meanwhile
		return Subscription{}, errors.Join(err2, ErrNotFound)
	}
	cur := &subs[i]
	cur.LastAttempt = s.now()
	if cur.TLSChange == nil || cur.TLSChange.Revision != approved {
		approved = ""
	}
	cur.TLSChange = nil
	cur.LastErrorCode = ""
	if err != nil {
		var fe *FetchError
		if !errors.As(err, &fe) {
			fe = &FetchError{Msg: "the subscription could not be loaded"}
		}
		if fe.Code() == ReasonEmpty && c.Usage.Expire > 0 && c.Usage.Expire <= cur.LastAttempt.Unix() {
			fe = &FetchError{Reason: ReasonExpired, Msg: "the subscription has expired"}
		}
		cur.LastErrorCode, cur.LastError = fe.Code(), fe.Msg
		return Subscription{}, errors.Join(fe, s.save(subs))
	}
	pending, err := s.apply(id, c.Profiles, unavailable, approved)
	if err != nil {
		cur.LastError = "the profiles could not be stored"
		var change *profile.TLSChange
		if errors.As(err, &change) {
			cur.TLSChange, cur.LastError = change, change.Error()
			err = &FetchError{Msg: cur.LastError}
		}
		return Subscription{}, errors.Join(err, s.save(subs))
	}
	if c.Title != "" {
		cur.Title = c.Title
	}
	cur.IntervalHours, cur.Usage, cur.Rejected, cur.LastFetch, cur.LastError = c.IntervalHours, c.Usage, c.Rejected, cur.LastAttempt, ""
	cur.PendingRemoval = pending
	if err := s.save(subs); err != nil {
		return Subscription{}, err
	}
	ps, err := s.Profiles.List()
	return public(*cur, ps), err
}

// apply matches the subscription's stored profiles with incoming and stores the difference. It
// returns the profiles kept only because they are connected. Called with s.mu held.
func (s *Service) apply(id string, incoming, unavailable []profile.Parsed, approved string) (pending []string, err error) {
	ps, err := s.Profiles.List()
	if err != nil {
		return nil, err
	}
	byKey := map[string][]string{} // key -> stored profile ids, in order
	for _, p := range ps {
		if p.SubscriptionID != id {
			continue
		}
		sec := map[string]string{}
		if p.SecretRef != "" {
			if sec, err = s.Secrets.Get(p.SecretRef); err != nil {
				return nil, err
			}
		}
		k := key(p, sec)
		byKey[k] = append(byKey[k], p.ID)
	}
	update := map[string]profile.Parsed{}
	var add []profile.Parsed
	for _, in := range incoming {
		settings, err := json.Marshal(in.Settings)
		if err != nil {
			return nil, err
		}
		k := key(profile.Profile{Protocol: in.Protocol, Settings: settings}, in.Secrets)
		if ids := byKey[k]; len(ids) > 0 {
			update[ids[0]], byKey[k] = in, ids[1:]
		} else {
			add = append(add, in)
		}
	}
	// A provider can publish a mixed list. An incompatible replacement
	// must not delete an existing, usable profile or change its settings.
	for _, in := range unavailable {
		settings, err := json.Marshal(in.Settings)
		if err != nil {
			return nil, err
		}
		k := key(profile.Profile{Protocol: in.Protocol, Settings: settings}, in.Secrets)
		if ids := byKey[k]; len(ids) > 0 {
			byKey[k] = ids[1:]
		}
	}
	connected := ""
	if s.Connected != nil {
		connected = s.Connected()
	}
	var remove []string
	for _, ids := range byKey {
		for _, pid := range ids {
			if pid == connected {
				pending = append(pending, pid)
			} else {
				remove = append(remove, pid)
			}
		}
	}
	return pending, s.Profiles.ApplyConfirmedSubscription(id, update, add, remove, approved)
}

// key identifies a subscription profile across refreshes: protocol, server and port, and a hash
// of its secrets (the user id or password).
func key(p profile.Profile, secrets map[string]string) string {
	h := sha256.New()
	h.Write([]byte(string(p.Protocol) + "\x00" + p.Server() + "\x00"))
	names := make([]string, 0, len(secrets))
	for k := range secrets {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		h.Write([]byte(k + "=" + secrets[k] + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Reap removes profiles that left their subscription while connected, once they are not.
func (s *Service) Reap() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err := s.load()
	if err != nil {
		return err
	}
	connected := ""
	if s.Connected != nil {
		connected = s.Connected()
	}
	changed := false
	var errs []error
	for i := range subs {
		var gone []string
		subs[i].PendingRemoval = slices.DeleteFunc(subs[i].PendingRemoval, func(id string) bool {
			if id == connected {
				return false
			}
			gone = append(gone, id)
			return true
		})
		if len(gone) > 0 {
			changed = true
			errs = append(errs, s.Profiles.ApplySubscription(subs[i].ID, nil, nil, gone))
		}
	}
	if changed {
		errs = append(errs, s.save(subs))
	}
	return errors.Join(errs...)
}

// Due returns the subscriptions whose interval has passed, or whose last attempt failed an hour
// ago or more.
func (s *Service) Due(now time.Time) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err := s.load()
	if err != nil {
		return nil
	}
	var ids []string
	for _, sub := range subs {
		next := sub.LastFetch.Add(time.Duration(max(sub.IntervalHours, 1)) * time.Hour)
		if sub.LastError != "" {
			next = sub.LastAttempt.Add(retryAfter)
		}
		if !now.Before(next) {
			ids = append(ids, sub.ID)
		}
	}
	return ids
}

// Delete removes a subscription and its URL. Its profiles are deleted with deleteProfiles, except
// the connected one; the others become ordinary profiles.
func (s *Service) Delete(id string, deleteProfiles bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, subs, err := s.find(id)
	if err != nil {
		return err
	}
	if deleteProfiles {
		ps, err := s.Profiles.List()
		if err != nil {
			return err
		}
		var remove []string
		for _, p := range ps {
			if p.SubscriptionID == id && (s.Connected == nil || p.ID != s.Connected()) {
				remove = append(remove, p.ID)
			}
		}
		if err := s.Profiles.ApplySubscription(id, nil, nil, remove); err != nil {
			return err
		}
	}
	if err := s.Profiles.DetachSubscription(id); err != nil {
		return err
	}
	subs = slices.DeleteFunc(subs, func(x Subscription) bool { return x.ID == id })
	if err := s.save(subs); err != nil {
		return err
	}
	return s.Secrets.Delete(sub.URLRef)
}

// find returns a stored subscription and the whole list. Called with s.mu held.
func (s *Service) find(id string) (Subscription, []Subscription, error) {
	subs, err := s.load()
	if err != nil {
		return Subscription{}, nil, err
	}
	for _, x := range subs {
		if x.ID == id {
			return x, subs, nil
		}
	}
	return Subscription{}, nil, ErrNotFound
}
