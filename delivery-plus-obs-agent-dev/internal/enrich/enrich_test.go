package enrich

import (
	"testing"

	"github.com/delivery-plus/obs-agent/internal/model"
)

func TestApplyAddsDeploymentMetadata(t *testing.T) {
	rec := &model.Record{Resource: map[string]string{"service.name": "orders"}}
	New(Config{Environment: "staging", HostName: "host-1"}).Apply(rec)
	if rec.Resource["deployment.environment"] != "staging" || rec.Resource["host.name"] != "host-1" {
		t.Errorf("resource = %v", rec.Resource)
	}
	if rec.Resource["service.name"] != "orders" {
		t.Errorf("service.name changed: %v", rec.Resource)
	}
}

func TestApplyDoesNotOverwriteSourceValues(t *testing.T) {
	rec := &model.Record{Resource: map[string]string{"deployment.environment": "from-source"}}
	New(Config{Environment: "staging"}).Apply(rec)
	if rec.Resource["deployment.environment"] != "from-source" {
		t.Errorf("overwrote source value: %v", rec.Resource)
	}
}

func TestServiceNameFallbacks(t *testing.T) {
	rec := &model.Record{Resource: map[string]string{"container.name": "c1"}}
	New(Config{}).Apply(rec)
	if rec.Resource["service.name"] != "c1" {
		t.Errorf("service.name = %q", rec.Resource["service.name"])
	}
	rec = &model.Record{}
	New(Config{}).Apply(rec)
	if rec.Resource["service.name"] != "unknown_service" {
		t.Errorf("service.name = %q", rec.Resource["service.name"])
	}
}
