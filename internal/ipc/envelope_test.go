package ipc

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func testRouter() *Router {
	r := NewRouter()
	Register(r, "hello", func(_ context.Context, p HelloParams) (HelloResult, error) {
		return HelloResult{ServiceVersion: "test", Protocol: ProtocolVersion}, nil
	})
	return r
}

func dispatch(t *testing.T, r *Router, line string) Response {
	t.Helper()
	resp := r.Dispatch(context.Background(), []byte(line))
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s -> %s", line, b)
	return resp
}

func wantCode(t *testing.T, resp Response, code string) {
	t.Helper()
	if resp.Error == nil || resp.Error.Code != code {
		t.Fatalf("got %+v, want error %s", resp, code)
	}
}

func TestEnvelopeOK(t *testing.T) {
	resp := dispatch(t, testRouter(), `{"v":1,"id":"r1","method":"hello","params":{"clientVersion":"0.1"}}`)
	if resp.Error != nil || resp.ID != "r1" || resp.V != 1 {
		t.Fatalf("unexpected %+v", resp)
	}
	if res, ok := resp.Result.(HelloResult); !ok || res.Protocol != 1 {
		t.Fatalf("result %+v", resp.Result)
	}
}

func TestEnvelopeRejects(t *testing.T) {
	big := `{"v":1,"id":"r","method":"hello","params":{"clientVersion":"` + strings.Repeat("a", MaxMessageSize) + `"}}`
	cases := map[string]string{
		"unknown method":         `{"v":1,"id":"r","method":"nope","params":{}}`,
		"unknown params field":   `{"v":1,"id":"r","method":"hello","params":{"clientVersion":"1","x":1}}`,
		"unknown envelope field": `{"v":1,"id":"r","method":"hello","params":{"clientVersion":"1"},"extra":true}`,
		"wrong type":             `{"v":1,"id":"r","method":"hello","params":{"clientVersion":5}}`,
		"missing required":       `{"v":1,"id":"r","method":"hello","params":{}}`,
		"incompatible v":         `{"v":2,"id":"r","method":"hello","params":{"clientVersion":"1"}}`,
		"missing v":              `{"id":"r","method":"hello","params":{"clientVersion":"1"}}`,
		"missing id":             `{"v":1,"method":"hello","params":{"clientVersion":"1"}}`,
		"not json":               `hello`,
		"oversized":              big,
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			resp := testRouter().Dispatch(context.Background(), []byte(line))
			wantCode(t, resp, CodeBadRequest)
		})
	}
}

func TestEnvelopeHandlerErrors(t *testing.T) {
	r := NewRouter()
	var logs strings.Builder
	r.Log = slog.New(slog.NewTextHandler(&logs, nil))
	Register(r, "x.typed", func(context.Context, Empty) (Empty, error) {
		return Empty{}, Errorf(CodeNotFound, "no such profile")
	})
	Register(r, "x.plain", func(context.Context, Empty) (Empty, error) {
		return Empty{}, errSecretLeak
	})
	wantCode(t, dispatch(t, r, `{"v":1,"id":"a","method":"x.typed"}`), CodeNotFound)
	resp := dispatch(t, r, `{"v":1,"id":"b","method":"x.plain","params":{}}`)
	wantCode(t, resp, CodeInternal)
	if strings.Contains(logs.String(), "hunter2") {
		t.Fatal("untyped error leaked to logs")
	}
	if strings.Contains(resp.Error.Message, "hunter2") {
		t.Fatal("untyped error message leaked to client")
	}
}

type leakErr struct{}

func (leakErr) Error() string { return "password hunter2 rejected" }

var errSecretLeak = leakErr{}
