package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"splitway/internal/engine"
)

// ProtocolVersion is the envelope "v" value (contracts/ipc-api.md).
const ProtocolVersion = 1

// MaxMessageSize is the largest accepted message line.
const MaxMessageSize = 8 << 20

// Error codes (contracts/ipc-api.md).
const (
	CodeBadRequest         = "BAD_REQUEST"
	CodeNotFound           = "NOT_FOUND"
	CodeProfileInvalid     = "PROFILE_INVALID"
	CodeProfileDuplicate   = "PROFILE_DUPLICATE_NAME"
	CodeRuleInvalid        = "RULE_INVALID"
	CodeEngineStartFailed  = "ENGINE_START_FAILED"
	CodeAuthFailed         = "AUTH_FAILED"
	CodeServerUnreachable  = "SERVER_UNREACHABLE"
	CodePolicyApplyFailed  = "POLICY_APPLY_FAILED"
	CodeVerifyFailed       = "VERIFY_FAILED"
	CodeInsufficientRights = "INSUFFICIENT_RIGHTS"
	CodeInternal           = "INTERNAL"
)

// Identity is derived from the request's named pipe, never from client parameters.
// An empty SID or an unavailable identity never authorizes machine key export.
type Identity struct {
	SID           string
	Administrator bool
	InstalledUI   bool // additional image check for subscription sharing
}

type callerKey struct{}

// caller resolves the current request while the pipe reader is paused in Dispatch.
// Most methods never need to open a token.
func caller(ctx context.Context) Identity {
	resolve, ok := ctx.Value(callerKey{}).(func() Identity)
	if !ok {
		return Identity{}
	}
	return resolve()
}

// Request is a client-to-service message.
type Request struct {
	V      int             `json:"v"`
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response is a service-to-client message: a reply (ID set) or an event (Event set).
type Response struct {
	V      int             `json:"v"`
	ID     string          `json:"id,omitempty"`
	Result any             `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
	Event  string          `json:"event,omitempty"`
	Data   any             `json:"data,omitempty"`
	Raw    json.RawMessage `json:"-"` // client side: undecoded result or event data
}

// Error is a typed IPC error. Message is human-readable and never contains secrets.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf builds a typed IPC error.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Empty is the params or result type of methods without fields.
type Empty struct{}

// Validator is implemented by params types with required fields or ranges.
type Validator interface{ Validate() error }

// Handler handles one method with raw params.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Router maps method names to handlers and validates envelopes.
type Router struct {
	methods map[string]Handler
	Log     *slog.Logger
}

// NewRouter returns an empty router.
func NewRouter() *Router { return &Router{methods: map[string]Handler{}, Log: slog.Default()} }

// Register adds a typed method. Params are decoded strictly: unknown fields and wrong types
// are rejected, then Validate runs if P implements Validator.
func Register[P, R any](r *Router, method string, fn func(context.Context, P) (R, error)) {
	r.methods[method] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p P
		if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			if err := decodeStrict(raw, &p); err != nil {
				return nil, Errorf(CodeBadRequest, "params: %v", err)
			}
		}
		if v, ok := any(&p).(Validator); ok {
			if err := v.Validate(); err != nil {
				return nil, Errorf(CodeBadRequest, "params: %v", err)
			}
		}
		return fn(ctx, p)
	}
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}

// Dispatch validates one request line and runs its handler.
func (r *Router) Dispatch(ctx context.Context, line []byte) Response {
	if len(line) > MaxMessageSize {
		return errResp("", Errorf(CodeBadRequest, "message exceeds %d bytes", MaxMessageSize))
	}
	var req Request
	if err := decodeStrict(line, &req); err != nil {
		return errResp("", Errorf(CodeBadRequest, "envelope: %v", err))
	}
	if req.V != ProtocolVersion {
		return errResp(req.ID, Errorf(CodeBadRequest, "incompatible protocol version %d, want %d", req.V, ProtocolVersion))
	}
	if req.ID == "" {
		return errResp("", Errorf(CodeBadRequest, "missing id"))
	}
	h, ok := r.methods[req.Method]
	if !ok {
		return errResp(req.ID, Errorf(CodeBadRequest, "unknown method %q", req.Method))
	}
	res, err := h(ctx, req.Params)
	if err != nil {
		return errResp(req.ID, r.toIPCError(req.Method, err))
	}
	if res == nil {
		res = Empty{}
	}
	return Response{V: ProtocolVersion, ID: req.ID, Result: res}
}

// toIPCError keeps typed errors and hides untyped ones, which may carry details we do not
// want on the wire.
func (r *Router) toIPCError(method string, err error) *Error {
	var ie *Error
	if errors.As(err, &ie) {
		return ie
	}
	var ee *engine.Error
	if errors.As(err, &ee) {
		return &Error{Code: string(ee.Code), Message: ee.Message}
	}
	// The raw error may contain a password or a subscription URL.
	r.Log.Error("handler failed", "method", method, "errorType", fmt.Sprintf("%T", err))
	return Errorf(CodeInternal, "internal error")
}

func errResp(id string, e *Error) Response {
	return Response{V: ProtocolVersion, ID: id, Error: e}
}

// HelloParams are the params of "hello".
type HelloParams struct {
	ClientVersion string `json:"clientVersion"`
}

// Validate requires clientVersion.
func (p *HelloParams) Validate() error {
	if p.ClientVersion == "" {
		return errors.New("clientVersion is required")
	}
	return nil
}

// HelloResult is the result of "hello".
type HelloResult struct {
	ServiceVersion string `json:"serviceVersion"`
	Protocol       int    `json:"protocol"`
}
