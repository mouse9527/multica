package oidcauth

import "time"

// SetNow replaces the provider's clock, for transaction expiry tests.
func SetNow(p *Provider, now func() time.Time) { p.now = now }
