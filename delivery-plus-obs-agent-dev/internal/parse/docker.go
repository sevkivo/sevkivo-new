// Package parse turns a raw source line into a Record.
package parse

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/delivery-plus/obs-agent/internal/model"
)

// dockerLine is the envelope written by Docker's json-file logging driver.
type dockerLine struct {
	Log    string    `json:"log"`
	Stream string    `json:"stream"`
	Time   time.Time `json:"time"`
}

// Docker parses one line of a Docker json-file log.
//
// Limitation: Docker splits very long messages (16 KiB) into several entries;
// they are emitted as separate records here.
func Docker(raw model.Raw) (model.Record, error) {
	var d dockerLine
	if err := json.Unmarshal(raw.Line, &d); err != nil {
		return model.Record{}, fmt.Errorf("parse docker json-file line: %w", err)
	}
	rec := model.Record{
		Timestamp:  d.Time,
		ObservedAt: raw.ObservedAt,
		Body:       strings.TrimRight(d.Log, "\r\n"),
		Attributes: make(map[string]string, 8),
		Resource:   make(map[string]string, len(raw.Meta)+4),
	}
	if rec.Timestamp.IsZero() {
		rec.Timestamp = raw.ObservedAt
	}
	if d.Stream != "" {
		rec.Attributes["log.iostream"] = d.Stream
	}
	for k, v := range raw.Meta {
		rec.Resource[k] = v
	}
	return rec, nil
}
