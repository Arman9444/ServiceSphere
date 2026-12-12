package config

import (
	"strings"
	"testing"
)

func prod() *Config {
	return &Config{Env: "production", JWTSecret: strings.Repeat("x", 48), CookieSecure: true, DBMaxConns: 5,
		PaymentGateway: "stripe", StripeSecretKey: "sk_test_placeholder", StripeWebhookSecret: "whsec_placeholder", PlatformFeeBps: 1000}
}

func TestProductionValidation(t *testing.T) {
	if err := prod().Validate(); err != nil {
		t.Fatalf("valid production config rejected: %v", err)
	}
	cases := map[string]func(c *Config){
		"short JWT secret":       func(c *Config) { c.JWTSecret = "short" },
		"insecure cookies":       func(c *Config) { c.CookieSecure = false },
		"stripe without keys":    func(c *Config) { c.StripeSecretKey = "" },
		"sandbox not allowed":    func(c *Config) { c.PaymentGateway, c.SandboxWebhookSecret = "sandbox", "s" },
		"sandbox without secret": func(c *Config) { c.PaymentGateway, c.AllowSandboxPayments = "sandbox", true },
		"fee out of range":       func(c *Config) { c.PlatformFeeBps = 9000 },
	}
	for name, mutate := range cases {
		c := prod()
		mutate(c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted, want an error", name)
		}
	}
	// A demo deployment may opt in to the sandbox explicitly.
	c := prod()
	c.PaymentGateway, c.AllowSandboxPayments, c.SandboxWebhookSecret = "sandbox", true, "long-random-secret"
	if err := c.Validate(); err != nil {
		t.Fatalf("explicit sandbox demo rejected: %v", err)
	}
}
