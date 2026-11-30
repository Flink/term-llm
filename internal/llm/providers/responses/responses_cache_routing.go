package responses

import "net/http"

// effectiveCacheRoutingID is the value sent as the session_id header: the
// cache routing ID when set, otherwise the conversation's own session ID.
func (r ResponsesRequest) effectiveCacheRoutingID() string {
	if r.CacheRoutingID != "" {
		return r.CacheRoutingID
	}
	return r.SessionID
}

func (r ResponsesRequest) setSessionIDHeader(header http.Header) {
	if id := r.effectiveCacheRoutingID(); id != "" {
		header.Set("session_id", id)
	}
}
