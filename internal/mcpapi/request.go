package mcpapi

// A tool call lives as long as the HTTP request carrying it. The SDK runs a
// call on a context detached from its request, which keeps the request's
// values and drops its end, so an agent that hung up would leave a take
// asking and its input playing; the request's end rides in as a value
// (Request) and every call is cancelled with it (untilRequestEnds).

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type requestEnd struct{}

// Request is h with each request's end carried to the tool call it holds.
func Request(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestEnd{}, r.Context().Done())))
	})
}

// untilRequestEnds cancels a call when the HTTP request that carried it ends.
func untilRequestEnds(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		end, ok := ctx.Value(requestEnd{}).(<-chan struct{})
		if !ok {
			return next(ctx, method, req)
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-end:
				cancel()
			case <-ctx.Done():
			}
		}()
		return next(ctx, method, req)
	}
}
