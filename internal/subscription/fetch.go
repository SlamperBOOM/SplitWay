package subscription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Timeout bounds one subscription request.
var Timeout = 15 * time.Second

// FetchError is a failed fetch (IPC SUBSCRIPTION_FETCH_FAILED). Its message never holds the URL,
// which is a secret.
type FetchError struct{ Msg string }

func (e *FetchError) Error() string { return e.Msg }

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
			return errors.New("only https:// subscription URLs are supported")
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
		var ue *url.Error
		switch {
		case ctx.Err() != nil:
			return nil, nil, &FetchError{Msg: fmt.Sprintf("no answer within %s", Timeout)}
		case errors.As(err, &ue):
			err = ue.Err // the url.Error text quotes the URL
		}
		return nil, nil, &FetchError{Msg: "the subscription cannot be fetched: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, &FetchError{Msg: fmt.Sprintf("the server answered HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	switch {
	case ctx.Err() != nil:
		return nil, nil, &FetchError{Msg: fmt.Sprintf("no answer within %s", Timeout)}
	case err != nil:
		return nil, nil, &FetchError{Msg: "the subscription cannot be read"}
	case len(body) > MaxBody:
		return nil, nil, &FetchError{Msg: "the subscription exceeds 1 MiB"}
	}
	return body, resp.Header, nil
}
