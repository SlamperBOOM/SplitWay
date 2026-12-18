package subscription

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestShareSubscription(t *testing.T) {
	const raw = "https://sub.example.com/a%2Fb?token=private%2Btest&empty=&v=1&v=2#x"
	for _, tc := range []string{"exact", "deleted", "changed", "unreadable", "wrong secret", "invalid URL"} {
		t.Run(tc, func(t *testing.T) {
			e := newEnv(t)
			e.svc.Fetch = func(_ context.Context, u string) ([]byte, http.Header, error) {
				if u != raw {
					t.Fatal("subscription URL changed")
				}
				return []byte(e.body), e.header, nil
			}
			s, err := e.svc.Add(t.Context(), raw)
			if err != nil {
				t.Fatal("add failed")
			}
			e.svc.Fetch = nil // sharing must work offline
			info, uri, err := e.svc.Share(s.ID, "", "")
			if err != nil || info.Name != "Lab" || info.Revision == "" || uri != "" {
				t.Fatal("bad preview")
			}
			list, err := e.svc.List()
			if err != nil {
				t.Fatal(err)
			}
			stored, subs, err := e.svc.find(s.ID)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal([]any{list, s, info})
			if strings.Contains(string(data), "private") || strings.Contains(string(data), stored.URLRef) {
				t.Fatal("secret in metadata")
			}
			switch tc {
			case "deleted":
				err = e.svc.Delete(s.ID, false)
			case "changed":
				subs[0].Title = "Other"
				err = e.svc.save(subs)
			case "unreadable":
				err = e.secrets.Delete(stored.URLRef)
			case "wrong secret", "invalid URL":
				value := map[string]string{"password": "private"}
				if tc == "invalid URL" {
					value = map[string]string{"url": "http://bad.example/private"}
				}
				subs[0].URLRef, err = e.secrets.Put(value)
				if err == nil {
					err = e.svc.save(subs)
				}
				if err == nil {
					info, _, err = e.svc.Share(s.ID, "", "")
				}
			}
			if err != nil {
				t.Fatal("fixture setup failed")
			}
			_, uri, err = e.svc.Share(s.ID, "", info.Revision)
			if tc == "exact" {
				if err != nil || uri != raw {
					t.Fatal("URL did not round-trip exactly")
				}
			} else if err == nil || uri != "" || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), stored.URLRef) {
				t.Fatal("export failed open or leaked details")
			}
		})
	}
}
