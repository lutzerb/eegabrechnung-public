package invoice

import (
	"errors"
	"net/textproto"
	"strings"
)

// IsRetryableSendError reports whether an SMTP error is temporary — rate limit,
// exhausted daily/monthly quota, greylisting, network trouble — so that the same
// message is worth sending again later. Permanent recipient errors (unknown
// mailbox, invalid address) are not retryable.
func IsRetryableSendError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{"quota", "rate limit", "rate-limit", "too many", "throttl", "limit exceeded", "limit reached", "try again", "temporar", "timeout", "timed out", "connection", "eof", "unavailable"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		// 4xx = transient by definition; 5xx = permanent (550/551/553 bad recipient etc.)
		return tpErr.Code >= 400 && tpErr.Code < 500
	}
	// Not an SMTP reply (dial/read/write errors): network problem, retry.
	return true
}
