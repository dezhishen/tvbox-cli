package tvbox

import "time"

// Options configures a Client.
type Options struct {
	// Host is the TV IP or hostname. It may also be "http://ip:port".
	Host string
	// Port overrides automatic discovery when greater than zero.
	Port int
	// Timeout is the per-request timeout. Default 5s.
	Timeout time.Duration
	// Version overrides runtime version detection, e.g. "5.6.3".
	Version string
	// VersionTTL is how long a detected version is cached. Default 60s.
	VersionTTL time.Duration
	// VerifyAttempts and VerifyInterval control ControlAndVerify polling.
	VerifyAttempts int
	VerifyInterval time.Duration
	// DiscoveryStart/DiscoveryEnd bound the port scan. Default 9978-9998.
	DiscoveryStart int
	DiscoveryEnd   int
}

func (o Options) withDefaults() Options {
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	if o.VersionTTL <= 0 {
		o.VersionTTL = 60 * time.Second
	}
	if o.VerifyAttempts <= 0 {
		o.VerifyAttempts = 5
	}
	if o.VerifyInterval <= 0 {
		o.VerifyInterval = 300 * time.Millisecond
	}
	if o.DiscoveryStart == 0 && o.DiscoveryEnd == 0 {
		o.DiscoveryStart = 9978
		o.DiscoveryEnd = 9998
	}
	if o.DiscoveryStart == 0 {
		o.DiscoveryStart = 9978
	}
	if o.DiscoveryEnd == 0 {
		o.DiscoveryEnd = 9998
	}
	return o
}
