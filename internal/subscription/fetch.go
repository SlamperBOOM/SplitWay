package subscription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"time"
)

// Timeout bounds one subscription request.
var Timeout = 15 * time.Second

type Reason string

const (
	ReasonAccess      Reason = "SUBSCRIPTION_ACCESS"
	ReasonMissing     Reason = "SUBSCRIPTION_MISSING"
	ReasonLimit       Reason = "SUBSCRIPTION_LIMIT"
	ReasonServer      Reason = "SUBSCRIPTION_SERVER"
	ReasonNetwork     Reason = "SUBSCRIPTION_NETWORK"
	ReasonEmpty       Reason = "SUBSCRIPTION_EMPTY"
	ReasonRejected    Reason = "SUBSCRIPTION_REJECTED"
	ReasonExpired     Reason = "SUBSCRIPTION_EXPIRED"
	ReasonFetchFailed Reason = "SUBSCRIPTION_FETCH_FAILED"
)

type FetchError struct {
	Reason Reason
	Msg    string
}

func (e *FetchError) Code() Reason {
	if e.Reason == "" {
		return ReasonFetchFailed
	}
	return e.Reason
}

func (e *FetchError) Error() string { return e.Msg }

var errRedirect = errors.New("only https:// subscription URLs are supported")

func httpReason(status int) Reason {
	switch status {
	case 401, 403:
		return ReasonAccess
	case 404, 410:
		return ReasonMissing
	case 429:
		return ReasonLimit
	}
	if status >= 500 && status < 600 {
		return ReasonServer
	}
	return ReasonFetchFailed
}

// Fetch GETs a subscription over https with User-Agent Splitway/<version>. client nil
// uses a default client; redirects to anything but https are refused.
func Fetch(ctx context.Context, client *http.Client, rawURL, version string) ([]byte, http.Header, error) {
	if _, err := ValidateURL(rawURL); err != nil {
		return nil, nil, &FetchError{Msg: err.Error()}
	}
	c := http.Client{}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		// net/http populates Referer before calling this hook, including the
		// previous URL's path and query, either of which may contain a token.
		r.Header.Del("Referer")
		if r.URL.Scheme != "https" || len(via) >= 5 {
			return errRedirect
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, &FetchError{Msg: "the subscription URL is invalid"}
	}
	req.Header.Set("User-Agent", "Splitway/"+version)
	// No keep-alive: an idle connection left open after the fetch is traffic while idle (SC-004).
	req.Close = true
	resp, err := c.Do(req)
	if err != nil {
		if errors.Is(err, errRedirect) {
			return nil, nil, &FetchError{Msg: errRedirect.Error()}
		}
		if ctx.Err() != nil {
			return nil, nil, &FetchError{Reason: ReasonNetwork, Msg: fmt.Sprintf("no answer within %s", Timeout)}
		}
		return nil, nil, &FetchError{Reason: ReasonNetwork, Msg: "the subscription cannot be fetched"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, &FetchError{Reason: httpReason(resp.StatusCode), Msg: fmt.Sprintf("the server answered HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	switch {
	case ctx.Err() != nil:
		return nil, nil, &FetchError{Reason: ReasonNetwork, Msg: fmt.Sprintf("no answer within %s", Timeout)}
	case err != nil:
		return nil, nil, &FetchError{Reason: ReasonNetwork, Msg: "the subscription cannot be read"}
	case len(body) > MaxBody:
		return nil, nil, &FetchError{Msg: "the subscription exceeds 1 MiB"}
	}
	return body, resp.Header, nil
}
