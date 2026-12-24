package metrics

import (
	"bytes"
	"strings"
	"testing"
)

func TestCounterAndGauge(t *testing.T) {
	r := New()
	c := r.Counter("x_total", "help")
	c.Inc()
	c.Add(4)
	c.Add(-3) // ignored
	if c.Value() != 5 {
		t.Errorf("counter = %d", c.Value())
	}
	if r.Counter("x_total", "help") != c {
		t.Error("same name and labels must return the same counter")
	}
	g := r.Gauge("depth", "")
	g.Set(7)
	g.Set(3)
	if g.Value() != 3 {
		t.Errorf("gauge = %d", g.Value())
	}
}

func TestLabelsAreDistinctSeries(t *testing.T) {
	r := New()
	r.Counter("drop_total", "d", "reason", "a").Add(1)
	r.Counter("drop_total", "d", "reason", "b").Add(2)
	var buf bytes.Buffer
	if err := r.WritePrometheus(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"# TYPE drop_total counter\n",
		`drop_total{reason="a"} 1` + "\n",
		`drop_total{reason="b"} 2` + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "# TYPE drop_total") != 1 {
		t.Errorf("TYPE line should appear once:\n%s", out)
	}
}

func TestCollectorRunsBeforeSnapshot(t *testing.T) {
	r := New()
	g := r.Gauge("live", "")
	n := int64(0)
	r.AddCollector(func() { n++; g.Set(n) })
	r.Snapshot()
	s := r.Snapshot()
	if s[0].Value != 2 {
		t.Errorf("value = %d, want 2", s[0].Value)
	}
}

func TestLabelEscaping(t *testing.T) {
	r := New()
	r.Counter("e_total", "", "rule", "a\"b\\c\nd").Inc()
	var buf bytes.Buffer
	_ = r.WritePrometheus(&buf)
	if !strings.Contains(buf.String(), `rule="a\"b\\c\nd"`) {
		t.Errorf("bad escaping: %s", buf.String())
	}
}
