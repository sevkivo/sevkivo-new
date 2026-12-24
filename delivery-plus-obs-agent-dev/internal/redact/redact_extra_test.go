package redact

// Added during verification; not compiled or run yet. The expectations were
// cross-checked against a Python port of the rules (see VERIFICATION_REPORT.md).

import (
	"strings"
	"testing"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestCardNumbersInGroupedRuns(t *testing.T) {
	r := New(Options{})
	cases := []struct{ name, in, want string }{
		{"preceded by another number", "order 12 4111 1111 1111 1111 ok", "order 12 [REDACTED:card] ok"},
		{"preceded by two numbers", "ids 100 200 4111 1111 1111 1111", "ids 100 200 [REDACTED:card]"},
		{"dashes", "pay 4111-1111-1111-1111.", "pay [REDACTED:card]."},
		{"two cards in one run", "4111 1111 1111 1111 4111 1111 1111 1111", "[REDACTED:card] [REDACTED:card]"},
		{"amex", "amex 3782 822463 10005 end", "amex [REDACTED:card] end"},
		{"mastercard", "mc 5555555555554444", "mc [REDACTED:card]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := r.String(c.in); got != c.want {
				t.Errorf("\n in:   %s\n got:  %s\n want: %s", c.in, got, c.want)
			}
		})
	}
}

func TestLongNumbersAreNotMistakenForCards(t *testing.T) {
	r := New(Options{})
	for _, s := range []string{
		"epoch ns 1700000000000000000 ok",
		"snowflake 1234567890123456789 done",
		"unbroken 12345678901234567890123456 x",
		"2024 01 15 12 30 45 123456 ts",
		"call +1 415 555 2671 now",
		"request took 1700000000000 ms",
	} {
		if got := r.String(s); got != s {
			t.Errorf("modified benign input:\n in:  %s\n got: %s", s, got)
		}
	}
}

func TestSecretsInMixedRealisticLines(t *testing.T) {
	r := New(Options{Emails: true})
	cases := []struct {
		in    string
		leaks []string
	}{
		{`{"level":"info","msg":"login","password":"hunter2","email":"jane@example.com"}`, []string{"hunter2", "jane@example.com"}},
		{`dial tcp: postgres://svc:p4ss@db:5432/app?sslmode=disable failed`, []string{"p4ss"}},
		{`curl -H "Authorization: Bearer abcdef0123456789" https://x`, []string{"abcdef0123456789"}},
		{`token=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhb`, []string{"eyJhbGci"}},
		{`AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE`, []string{"AKIAIOSFODNN7EXAMPLE"}},
	}
	for _, c := range cases {
		out := r.String(c.in)
		for _, leak := range c.leaks {
			if strings.Contains(out, leak) {
				t.Errorf("%q leaked in %q", leak, out)
			}
		}
	}
}

func TestResourceAndAttributeSensitiveKeysUseShortcutCorrectly(t *testing.T) {
	r := New(Options{})
	rec := &model.Record{
		Attributes: map[string]string{"X-Api-Key": "k", "Session_ID": "s", "plain": "v", "Set-Cookie": "c"},
		Resource:   map[string]string{"db.password": "p", "service.name": "orders"},
	}
	r.Apply(rec)
	for _, k := range []string{"X-Api-Key", "Session_ID", "Set-Cookie"} {
		if rec.Attributes[k] != "[REDACTED:key]" {
			t.Errorf("attribute %s = %q", k, rec.Attributes[k])
		}
	}
	if rec.Attributes["plain"] != "v" || rec.Resource["service.name"] != "orders" {
		t.Errorf("benign values changed: %v %v", rec.Attributes, rec.Resource)
	}
	if rec.Resource["db.password"] != "[REDACTED:key]" {
		t.Errorf("resource secret key not redacted: %v", rec.Resource)
	}
}

// Whatever follows a "token=SECRET" pair, the secret must not survive.
func FuzzRedactString(f *testing.F) {
	for _, s := range []string{
		"", "plain text", "password=x", "Bearer abcdefghijkl", "4111 1111 1111 1111",
		"-----BEGIN RSA PRIVATE KEY-----", "a@b.co", "https://u:p@h/", "eyJabcdefgh.eyJabcdefgh.abcdefghij",
		"\xff\xfe invalid utf8", strings.Repeat("9", 40), strings.Repeat("1 ", 30),
	} {
		f.Add(s)
	}
	r := New(Options{Emails: true})
	f.Fuzz(func(t *testing.T, s string) {
		_ = r.String(s) // must not panic
		if got := r.String("token=PLANTEDSECRET0 " + s); strings.Contains(got, "PLANTEDSECRET0") {
			t.Fatalf("planted secret survived: %q", got)
		}
	})
}
