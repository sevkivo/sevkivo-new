package investigator

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var (
	safeIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	safeIncidentID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

func ValidateIncident(in Incident, now time.Time) (Incident, error) {
	var errs []error
	checkIdentifier := func(label, value string, required bool) {
		if value == "" && !required {
			return
		}
		if !safeIdentifier.MatchString(value) {
			errs = append(errs, fmt.Errorf("%s must contain only letters, digits, '.', '_', ':', or '-'", label))
		}
	}
	if in.ID != "" && !safeIncidentID.MatchString(in.ID) {
		errs = append(errs, errors.New("incident_id must contain only letters, digits, '_' or '-'"))
	}
	if in.AlertName == "" || len(in.AlertName) > 128 {
		errs = append(errs, errors.New("alert_name is required and must be at most 128 characters"))
	}
	switch in.Severity {
	case "critical", "high", "medium", "low", "info":
	default:
		errs = append(errs, errors.New("severity must be one of critical, high, medium, low, info"))
	}
	checkIdentifier("service_name", in.ServiceName, true)
	checkIdentifier("host_name", in.HostName, false)
	checkIdentifier("environment", in.Environment, false)
	if strings.TrimSpace(in.Summary) == "" || len(in.Summary) > 1024 {
		errs = append(errs, errors.New("summary is required and must be at most 1024 bytes"))
	}
	if len(in.Description) > 4096 {
		errs = append(errs, errors.New("description must be at most 4096 bytes"))
	}
	for _, s := range []string{in.Summary, in.Description} {
		if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
			errs = append(errs, errors.New("summary and description must not contain control characters"))
			break
		}
	}
	if in.StartTime.IsZero() || in.EndTime.IsZero() {
		errs = append(errs, errors.New("start_time and end_time are required"))
	} else {
		in.StartTime = in.StartTime.UTC()
		in.EndTime = in.EndTime.UTC()
		if !in.StartTime.Before(in.EndTime) {
			errs = append(errs, errors.New("start_time must be before end_time"))
		}
		if in.EndTime.Sub(in.StartTime) > 6*time.Hour {
			errs = append(errs, errors.New("incident time window must not exceed 6 hours"))
		}
		if in.EndTime.After(now.Add(5 * time.Minute)) {
			errs = append(errs, errors.New("end_time must not be more than 5 minutes in the future"))
		}
	}
	if in.TraceID != "" {
		if len(in.TraceID) != 32 || !isHex(in.TraceID) {
			errs = append(errs, errors.New("trace_id must be 32 hexadecimal characters"))
		} else {
			in.TraceID = strings.ToLower(in.TraceID)
		}
	}
	if in.RequestID != "" && !safeIdentifier.MatchString(in.RequestID) {
		errs = append(errs, errors.New("request_id contains invalid characters"))
	}
	if len(in.Labels) > 16 {
		errs = append(errs, errors.New("labels must contain at most 16 entries"))
	}
	for key, value := range in.Labels {
		if !safeIdentifier.MatchString(key) || len(value) > 128 {
			errs = append(errs, errors.New("label keys must be identifiers and values must be at most 128 characters"))
			break
		}
	}
	return in, errors.Join(errs...)
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}
