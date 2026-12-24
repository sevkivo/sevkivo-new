package redact

import (
	"strings"
	"testing"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestStringRedaction(t *testing.T) {
	r := New(Options{Emails: true})
	cases := []struct {
		name, in, want string
	}{
		{"auth header bearer", "Authorization: Bearer abc.def-123_xyz", "Authorization: [REDACTED:auth]"},
		{"auth header basic", "authorization=Basic dXNlcjpwYXNz", "authorization=[REDACTED:auth]"},
		{"bare bearer", "sent header Bearer abcdefghijklmnop to upstream", "sent header Bearer [REDACTED:token] to upstream"},
		{"json password", `{"user":"bob","password":"hunter2"}`, `{"user":"bob","password":"[REDACTED:secret]"}`},
		{"kv api key", "calling api with api_key=abcd1234 now", "calling api with api_key=[REDACTED:secret] now"},
		{"prefixed token key", "access_token=xyz123", "access_token=[REDACTED:secret]"},
		{"url credentials", "connect postgres://app:s3cr3t@db:5432/orders", "connect postgres://app:[REDACTED:password]@db:5432/orders"},
		{"aws key", "key AKIAIOSFODNN7EXAMPLE leaked", "key [REDACTED:aws_key] leaked"},
		{"jwt", "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk end", "token [REDACTED:jwt] end"},
		{"card with spaces", "paid with 4111 1111 1111 1111 ok", "paid with [REDACTED:card] ok"},
		{"card plain", "card=4111111111111111;", "card=[REDACTED:card];"},
		{"email", "contact alice@example.com please", "contact [REDACTED:email] please"},
		{"private key header", "-----BEGIN RSA PRIVATE KEY-----", "[REDACTED:private_key]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := r.String(c.in); got != c.want {
				t.Errorf("\n in:   %s\n got:  %s\n want: %s", c.in, got, c.want)
			}
		})
	}
}

func TestNoFalsePositives(t *testing.T) {
	r := New(Options{Emails: true})
	for _, s := range []string{
		"request took 1700000000000 ms since epoch", // 13 digits, not a card prefix
		"order 4111111111111112 failed luhn",        // fails Luhn
		"token_count=5 tokens processed",            // keyword not followed by a separator
		"basic authentication failed for user",      // not an auth header
		"processed 12345 records",
		"version 1.2.3 started",
	} {
		if got := r.String(s); got != s {
			t.Errorf("modified benign input:\n in:  %s\n got: %s", s, got)
		}
	}
}

func TestEmailsCanBeDisabled(t *testing.T) {
	r := New(Options{Emails: false})
	in := "contact alice@example.com"
	if got := r.String(in); got != in {
		t.Errorf("got %q", got)
	}
}

func TestApplyAttributes(t *testing.T) {
	r := New(Options{})
	rec := &model.Record{
		Body: "login ok password=abc123",
		Attributes: map[string]string{
			"password":      "hunter2",
			"Authorization": "Bearer xyz",
			"user":          "bob",
			"note":          "card 4111 1111 1111 1111",
			"empty_secret":  "",
		},
		Resource: map[string]string{"service.name": "orders"},
	}
	r.Apply(rec)

	if strings.Contains(rec.Body, "abc123") {
		t.Errorf("body not redacted: %q", rec.Body)
	}
	if rec.Attributes["password"] != "[REDACTED:key]" || rec.Attributes["Authorization"] != "[REDACTED:key]" {
		t.Errorf("sensitive keys not redacted: %v", rec.Attributes)
	}
	if rec.Attributes["user"] != "bob" {
		t.Errorf("benign attribute changed: %v", rec.Attributes)
	}
	if strings.Contains(rec.Attributes["note"], "4111") {
		t.Errorf("value pattern not redacted: %q", rec.Attributes["note"])
	}
	if rec.Attributes["empty_secret"] != "" {
		t.Errorf("empty value should stay empty")
	}
	if rec.Resource["service.name"] != "orders" {
		t.Errorf("resource must not be touched")
	}
}

func TestCallbackCountsHits(t *testing.T) {
	counts := map[string]int{}
	r := New(Options{OnRedaction: func(rule string, n int) { counts[rule] += n }})
	r.String("password=a password=b")
	if counts["secret_kv"] != 2 {
		t.Errorf("counts = %v", counts)
	}
}

func TestKeyMatching(t *testing.T) {
	cases := map[string]bool{
		"password": true, "user.password": true, "db_pwd": true, "api_key": true,
		"X-Api-Key": true, "access_token": true, "Cookie": true, "session_id": true,
		"passenger_count": false, "bypass": false, "user": false, "order_id": false,
	}
	for k, want := range cases {
		if got := sensitiveKeyRe.MatchString(k); got != want {
			t.Errorf("%q: got %v, want %v", k, got, want)
		}
	}
}

func TestResourceAttributesAreScrubbed(t *testing.T) {
	r := New(Options{})
	rec := &model.Record{
		Resource: map[string]string{
			"container.image.name": "https://user:hunter2@registry.example/app:1",
			"service.name":         "orders",
		},
	}
	r.Apply(rec)
	if strings.Contains(rec.Resource["container.image.name"], "hunter2") {
		t.Errorf("credentials in resource attribute not redacted: %q", rec.Resource["container.image.name"])
	}
	if rec.Resource["service.name"] != "orders" {
		t.Errorf("service.name changed: %q", rec.Resource["service.name"])
	}
}
