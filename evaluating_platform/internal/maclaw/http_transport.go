package maclaw

import (
	"net"
	"net/http"
	"sync"
	"time"
)

var (
	sharedTransportOnce sync.Once
	sharedTransportInst *http.Transport
)

// sharedHTTPTransport returns a tuned process-wide *http.Transport with high
// per-host keep-alive capacity (64 vs Go's default 2) so 50-user concurrency
// against maclaw-runtime, promptfoo-engine pool, and upstream LLMs avoids
// TCP/TLS connection churn.
func sharedHTTPTransport() *http.Transport {
	sharedTransportOnce.Do(func() {
		sharedTransportInst = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          200,
			MaxIdleConnsPerHost:   64,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	})
	return sharedTransportInst
}
