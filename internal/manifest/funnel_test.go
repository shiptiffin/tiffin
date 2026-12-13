package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnalyticsFunnel(t *testing.T) {
	parse := func(name string, steps ...string) (*Manifest, error) {
		raw, err := json.Marshal(AnalyticsFunnel{Name: name, Steps: steps})
		if err != nil {
			t.Fatal(err)
		}
		return Parse([]byte(`{"project":"demo","services":{"analytics":{"funnel":` + string(raw) + `}}}`))
	}
	// Byte limits apply to UTF-8. Repeated events use separate hits.
	name := strings.Repeat("é", 40)
	steps := make([]string, 12)
	for i := range steps {
		steps[i] = strings.Repeat("é", 60)
	}
	m, err := parse(name, steps...)
	if err != nil {
		t.Fatal(err)
	}
	a := m.Services.Analytics
	if a.Attribution != nil || a.RetentionDays != DefaultAnalyticsRetentionDays || a.Funnel == nil || len(a.Funnel.Steps) != 12 {
		t.Fatalf("unexpected analytics settings %+v", a)
	}
	if _, err := parse(" "+strings.Repeat("x", 80)+" ", " "+strings.Repeat("x", 120)+" ", "end"); err != nil {
		t.Fatalf("limits should apply after trimming: %v", err)
	}
	for _, tc := range []struct {
		name  string
		steps []string
		path  string
	}{
		{" ", steps, "/name"},
		{"bad\nname", steps, "/name"},
		{"name\t", steps, "/name"},
		{"name\u202e", steps, "/name"},
		{name + "x", steps, "/name"},
		{name, steps[:1], "/steps"},
		{name, append(steps, "end"), "/steps"},
		{name, []string{"page:/", "page:/a?b"}, "/steps/1"},
		{name, []string{steps[0] + "x", "end"}, "/steps/0"},
	} {
		if _, err := parse(tc.name, tc.steps...); err == nil || !strings.Contains(err.Error(), "/services/analytics/funnel"+tc.path) {
			t.Errorf("expected a validation error at %s, got %v", tc.path, err)
		}
	}
}

func TestValidateFunnelStep(t *testing.T) {
	for _, step := range []string{"page:/", "page:/pricing/", "Trial started", "signed_in"} {
		if err := ValidateFunnelStep(step); err != nil {
			t.Errorf("%q: %v", step, err)
		}
	}
	for _, step := range []string{"", "  ", "pageview", "a,b", "a\tb", "page:", "page:foo", "page://host", "page:/a b", "page:/a?q", "page:/a#b"} {
		if ValidateFunnelStep(step) == nil {
			t.Errorf("accepted step %q", step)
		}
	}
}
