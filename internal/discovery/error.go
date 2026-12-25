package discovery

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// The stable codes a failed search is published with.
const (
	codeQuota       = "quota_exceeded"
	codeInvalidKey  = "invalid_api_key"
	codeAPIDisabled = "api_disabled"
	codeBlocked     = "youtube_blocked"
	codeNotFound    = "not_found"
	codeRefused     = "youtube_refused"
	codeUnavailable = "youtube_unavailable"
)

// Error is a failure safe to publish: neither its code nor its message carries what YouTube answered.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

// refusal names the reason YouTube gives, when it is one a client can act on.
func refusal(status int, body io.Reader) *Error {
	var answer struct {
		Error struct {
			Errors  []struct{ Reason string }
			Details []struct{ Reason string }
		}
	}
	_ = json.NewDecoder(body).Decode(&answer)
	// The details are more precise: they tell an invalid key from any other bad request.
	for _, given := range append(answer.Error.Details, answer.Error.Errors...) {
		switch given.Reason {
		case "quotaExceeded", "dailyLimitExceeded", "rateLimitExceeded", "RATE_LIMIT_EXCEEDED":
			return &Error{Code: codeQuota, Message: "youtube quota exceeded"}
		case "API_KEY_INVALID":
			return &Error{Code: codeInvalidKey, Message: "youtube API key refused"}
		case "accessNotConfigured", "SERVICE_DISABLED":
			return &Error{Code: codeAPIDisabled, Message: "youtube data API not enabled for this key"}
		case "playlistNotFound":
			return &Error{Code: codeNotFound, Message: "youtube playlist not found"}
		}
	}
	if status >= http.StatusInternalServerError {
		return &Error{Code: codeUnavailable, Message: fmt.Sprintf("youtube HTTP %d", status)}
	}
	return &Error{Code: codeRefused, Message: fmt.Sprintf("youtube HTTP %d", status)}
}
