package client

import (
	"context"
	"net/http"
	"strings"
)

// ReplayHeader is the response header haij sets on an answer replayed
// from its Idempotency-Key cache (haij#2571). Older servers do not send
// it; see ResponseInfo for what is detected without it.
const ReplayHeader = "Idempotent-Replayed"

// ResponseInfo reports how the server answered the last write (POST,
// PATCH, PUT or DELETE) a call made. Pass one with WithResponseInfo to
// learn whether that answer was a replay.
//
// haij keeps an Idempotency-Key's answer for 24 hours and answers a
// request with the same key, method, path and body from that cache,
// with status 200, without doing anything (haij-cli#47). Replayed is
// true when:
//   - the answer carries ReplayHeader: true, or
//   - the request sent a key to an endpoint whose fresh answer is not
//     200 (a create's 201, a queued job's 202) and the answer was 200,
//     which only a replay gives. This works without haij#2571.
//
// A 200-on-200 endpoint (publication, archival) replays undetectably
// until the server sends ReplayHeader, which is why the CLI derives no
// key for those (haij-cli#47).
type ResponseInfo struct {
	// Status is the HTTP status of the write's answer.
	Status int
	// Replayed is true when the answer came from the server's
	// Idempotency-Key cache: that request changed nothing.
	Replayed bool

	fresh int
}

type responseInfoKey struct{}

// WithResponseInfo returns a context that makes the client fill info
// when it answers a write.
func WithResponseInfo(ctx context.Context, info *ResponseInfo) context.Context {
	return context.WithValue(ctx, responseInfoKey{}, info)
}

func responseInfoFrom(ctx context.Context) *ResponseInfo {
	info, _ := ctx.Value(responseInfoKey{}).(*ResponseInfo)
	return info
}

// expectFresh records the status the endpoint about to be called answers
// a fresh (not replayed) write with, so a 200 can be read as a replay.
func expectFresh(ctx context.Context, status int) {
	if info := responseInfoFrom(ctx); info != nil {
		info.fresh = status
	}
}

// noteResponse fills the context's ResponseInfo, if any, for a write.
// A GET (such as PublishForm's follow-up read) leaves it alone.
func noteResponse(ctx context.Context, method string, keySent bool, resp *http.Response) {
	info := responseInfoFrom(ctx)
	if info == nil || method == http.MethodGet || method == http.MethodHead {
		return
	}
	fresh := info.fresh
	info.fresh = 0 // one expectFresh per write
	info.Status = resp.StatusCode
	info.Replayed = false
	if !keySent || resp.StatusCode/100 != 2 {
		return
	}
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get(ReplayHeader)), "true") {
		info.Replayed = true
		return
	}
	if fresh != 0 && fresh != http.StatusOK && resp.StatusCode == http.StatusOK {
		info.Replayed = true
	}
}
