// Package enrich adds deployment-level metadata to records. Source-specific
// metadata (container name, compose service) is attached by the source adapter;
// this stage adds what is known about the deployment and guarantees that
// service.name is always set.
package enrich

import "github.com/delivery-plus/obs-agent/internal/model"

type Config struct {
	Environment string
	HostName    string
}

type Enricher struct{ cfg Config }

func New(cfg Config) *Enricher { return &Enricher{cfg: cfg} }

// Apply never overwrites values already provided by the source.
func (e *Enricher) Apply(rec *model.Record) {
	if rec.Resource == nil {
		rec.Resource = make(map[string]string, 4)
	}
	setDefault(rec.Resource, "deployment.environment", e.cfg.Environment)
	setDefault(rec.Resource, "host.name", e.cfg.HostName)
	if rec.Resource["service.name"] == "" {
		name := rec.Resource["container.name"]
		if name == "" {
			name = rec.Resource["container.id"]
		}
		if name == "" {
			name = "unknown_service"
		}
		rec.Resource["service.name"] = name
	}
}

func setDefault(m map[string]string, k, v string) {
	if v == "" {
		return
	}
	if m[k] == "" {
		m[k] = v
	}
}
