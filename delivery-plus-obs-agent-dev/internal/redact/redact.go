// Package redact removes secrets and PII from records before they leave the
// host.
//
// Redaction is best-effort pattern matching. It cannot guarantee that every
// possible secret is detected; treat it as one layer of defense, not as a
// substitute for keeping secrets out of logs in the first place.
package redact

import (
	"regexp"
	"strings"

	"github.com/delivery-plus/obs-agent/internal/model"
)

type Options struct {
	// Emails enables e-mail address redaction.
	Emails bool
	// OnRedaction, when set, is called with the rule name and the number of
	// replacements each time a rule fires.
	OnRedaction func(rule string, n int)
}

type rule struct {
	name string
	re   *regexp.Regexp
	repl string                            // used when fn == nil
	fn   func(match string) (string, bool) // returns replacement and whether it counts as a hit
	// hint is a cheap necessary condition for re to match: it must return true
	// whenever re could match s, and may return true when it cannot. It lets
	// the common no-secret case skip the (comparatively slow) regexp entirely.
	// lower is strings.ToLower(s). A nil hint means "always run". Hints are
	// ASCII-only: they deliberately do not mirror the exotic Unicode case
	// folding of (?i) (e.g. U+017F for "s"), so a log line that spells a
	// keyword with such look-alike letters is not scrubbed by that rule.
	hint func(s, lower string) bool
}

type Redactor struct {
	rules        []rule
	sensitiveKey *regexp.Regexp
	on           func(rule string, n int)
}

var sensitiveKeyRe = regexp.MustCompile(`(?i)(^|[._-])(pass(word|wd|phrase)?|pwd)($|[._-])|secret|token|authorization|api[_-]?key|access[_-]?key|private[_-]?key|cookie|credential|session[_-]?id`)

// New builds a Redactor. It is safe for concurrent use.
func New(opts Options) *Redactor {
	rules := []rule{
		{name: "private_key", hint: func(s, _ string) bool { return strings.Contains(s, "PRIVATE KEY") }, re: regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----)?`), repl: "[REDACTED:private_key]"},
		{name: "jwt", hint: func(s, _ string) bool { return strings.Contains(s, "eyJ") }, re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), repl: "[REDACTED:jwt]"},
		{name: "auth_header", hint: func(_, l string) bool { return strings.Contains(l, "authorization") }, re: regexp.MustCompile(`(?i)(\bauthorization["']?\s*[:=]\s*["']?)(?:(?:bearer|basic|digest|token)\s+)?[A-Za-z0-9\-._~+/=]+`), repl: "${1}[REDACTED:auth]"},
		{name: "bearer", hint: func(_, l string) bool { return strings.Contains(l, "bearer") }, re: regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9\-._~+/]{8,}=*`), repl: "${1} [REDACTED:token]"},
		{name: "aws_access_key", hint: func(s, _ string) bool { return strings.Contains(s, "AKIA") || strings.Contains(s, "ASIA") }, re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), repl: "[REDACTED:aws_key]"},
		{name: "url_credentials", hint: func(s, _ string) bool { return strings.Contains(s, "://") && strings.Contains(s, "@") }, re: regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s:/@]+):([^\s@/]+)@`), repl: "${1}:[REDACTED:password]@"},
		{name: "secret_kv", hint: func(_, l string) bool { return containsAny(l, "pass", "pwd", "secret", "token", "key") }, re: regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key))(["']?\s*[:=]\s*["']?)([^\s"',;&}\]]+)`), repl: "${1}${2}[REDACTED:secret]"},
		{name: "card", hint: func(s, _ string) bool { return digitCount(s) >= 13 }, re: regexp.MustCompile(`\b(?:\d[ -]?){13,32}\b`), fn: cardReplace},
	}
	if opts.Emails {
		rules = append(rules, rule{name: "email", hint: func(s, _ string) bool { return strings.Contains(s, "@") }, re: regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`), repl: "[REDACTED:email]"})
	}
	return &Redactor{rules: rules, sensitiveKey: sensitiveKeyRe, on: opts.OnRedaction}
}

// Apply redacts the record body and attribute values in place. Attributes
// whose key looks sensitive are replaced entirely. Resource attributes
// (container name, image, enrichment metadata) are scanned as well, so
// nothing leaves the host unscrubbed.
func (r *Redactor) Apply(rec *model.Record) {
	rec.Body = r.String(rec.Body)
	for k, v := range rec.Attributes {
		if r.isSensitiveKey(k) {
			if v != "" {
				rec.Attributes[k] = "[REDACTED:key]"
				r.hit("sensitive_key", 1)
			}
			continue
		}
		rec.Attributes[k] = r.String(v)
	}
	for k, v := range rec.Resource {
		if r.isSensitiveKey(k) {
			if v != "" {
				rec.Resource[k] = "[REDACTED:key]"
				r.hit("sensitive_key", 1)
			}
			continue
		}
		rec.Resource[k] = r.String(v)
	}
}

// String redacts a single string.
func (r *Redactor) String(s string) string {
	if s == "" {
		return s
	}
	lower := strings.ToLower(s) // no allocation when s has no upper-case ASCII
	for _, ru := range r.rules {
		if ru.hint != nil && !ru.hint(s, lower) {
			continue
		}
		hits := 0
		if ru.fn != nil {
			s = ru.re.ReplaceAllStringFunc(s, func(m string) string {
				out, ok := ru.fn(m)
				if ok {
					hits++
				}
				return out
			})
		} else {
			locs := ru.re.FindAllStringIndex(s, -1)
			if len(locs) == 0 {
				continue
			}
			hits = len(locs)
			s = ru.re.ReplaceAllString(s, ru.repl)
		}
		if hits > 0 {
			r.hit(ru.name, hits)
			lower = strings.ToLower(s) // s changed
		}
	}
	return s
}

func (r *Redactor) isSensitiveKey(k string) bool {
	// Every alternative of sensitiveKeyRe contains one of these substrings.
	if !containsAny(strings.ToLower(k), "pass", "pwd", "secret", "token", "key", "authorization", "cookie", "credential", "session") {
		return false
	}
	return r.sensitiveKey.MatchString(k)
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func digitCount(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}

func (r *Redactor) hit(rule string, n int) {
	if r.on != nil {
		r.on(rule, n)
	}
}

// cardReplace redacts the first payment-card-looking number inside a run of
// digits that may be split into groups by spaces or dashes: right length, a
// known issuer prefix and a valid Luhn checksum. The prefix check avoids
// mangling 13-digit epoch-millisecond timestamps. For grouped input the number
// may be preceded or followed by other digit groups ("id 12 4111 1111 1111 1111"),
// so windows that start and end on group boundaries are tried. An unbroken run
// of digits is only judged as a whole, which keeps long numeric IDs intact.
func cardReplace(m string) (string, bool) {
	core := strings.TrimRight(m, " -")
	suffix := m[len(core):]

	pos := make([]int, 0, len(core)) // byte offset of every digit in core
	for i := 0; i < len(core); i++ {
		if core[i] >= '0' && core[i] <= '9' {
			pos = append(pos, i)
		}
	}
	digits := make([]byte, len(pos))
	groupStart := make([]bool, len(pos))
	groupEnd := make([]bool, len(pos))
	for j, p := range pos {
		digits[j] = core[p]
		groupStart[j] = p == 0 || !isDigit(core[p-1])
		groupEnd[j] = p == len(core)-1 || !isDigit(core[p+1])
	}
	var out strings.Builder
	last := 0 // bytes of core already copied to out
	redacted := false
	for start := 0; start < len(digits); {
		found := false
		if groupStart[start] {
			for n := 19; n >= 13; n-- {
				end := start + n - 1
				if end >= len(digits) || !groupEnd[end] {
					continue
				}
				if looksLikeCard(digits[start : end+1]) {
					out.WriteString(core[last:pos[start]])
					out.WriteString("[REDACTED:card]")
					last = pos[end] + 1
					start = end + 1
					redacted, found = true, true
					break
				}
			}
		}
		if !found {
			start++
		}
	}
	if !redacted {
		return m, false
	}
	out.WriteString(core[last:])
	out.WriteString(suffix)
	return out.String(), true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func looksLikeCard(d []byte) bool {
	if len(d) < 13 || len(d) > 19 {
		return false
	}
	switch {
	case d[0] == '4':
	case d[0] == '5' && d[1] >= '1' && d[1] <= '5':
	case d[0] == '2' && d[1] >= '2' && d[1] <= '7':
	case d[0] == '3' && (d[1] == '4' || d[1] == '7'):
	case d[0] == '6':
	default:
		return false
	}
	return luhn(d)
}

func luhn(d []byte) bool {
	sum, alt := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if alt {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		alt = !alt
	}
	return sum%10 == 0
}
