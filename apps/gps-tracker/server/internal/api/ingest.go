package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"gps-tracker-server/internal/history"
	"gps-tracker-server/internal/tracker"
)

// Report is one position report as both transports send it: the body of
// POST /api/v1/trackers/{id}/location and the payload on MQTT's
// trackers/{id}/location. The tracker ID comes from the path or topic.
//
// Lat and Lon are pointers so a missing or null coordinate is an error,
// not a silent 0; an explicit 0 is a real coordinate.
type Report struct {
	Label     string     `json:"label,omitempty"`
	Lat       *float64   `json:"lat"`
	Lon       *float64   `json:"lon"`
	Alt       float64    `json:"alt,omitempty"`
	Speed     float64    `json:"speed,omitempty"`
	Heading   float64    `json:"heading,omitempty"`
	Timestamp *time.Time `json:"timestamp,omitempty"`
	// Team is an optional device-side hint (set on a T-Beam via a Cardputer
	// LoRa config push) naming the preset team this tracker should default
	// to -- see game.Store.AutoAssignIfUnassigned's doc for exactly when
	// it's honored. Never required, never fails ingest if absent, empty,
	// or unrecognized.
	Team string `json:"team,omitempty"`
}

// MaxReportBytes caps one report on both transports. A larger body is
// rejected whole, never cut down to a prefix that happens to parse.
const MaxReportBytes = 64 << 10

// ErrReportTooLarge is a report over MaxReportBytes (HTTP answers 413).
var ErrReportTooLarge = fmt.Errorf("report larger than %d bytes", MaxReportBytes)

// DecodeReport parses one report: exactly one JSON value, then the end of
// the data (whitespace aside). Anything after it is an error, on both
// transports.
func DecodeReport(data []byte) (Report, error) {
	if len(data) > MaxReportBytes {
		return Report{}, ErrReportTooLarge
	}
	var r Report
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&r); err != nil {
		return Report{}, fmt.Errorf("invalid JSON: %w", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Report{}, fmt.Errorf("invalid JSON: data after the report")
	}
	return r, nil
}

// Position validates r for trackerID: coordinates present and in range.
func (r Report) Position(trackerID string) (tracker.Position, error) {
	if r.Lat == nil {
		return tracker.Position{}, fmt.Errorf("lat is required")
	}
	if r.Lon == nil {
		return tracker.Position{}, fmt.Errorf("lon is required")
	}
	ts := time.Now().UTC()
	if r.Timestamp != nil {
		ts = *r.Timestamp
	}
	pos := tracker.Position{
		TrackerID: trackerID,
		Label:     r.Label,
		Lat:       *r.Lat,
		Lon:       *r.Lon,
		Alt:       r.Alt,
		Speed:     r.Speed,
		Heading:   r.Heading,
		Timestamp: ts,
	}
	if err := pos.Validate(); err != nil {
		return tracker.Position{}, err
	}
	return pos, nil
}

// Ingest is the one position path for HTTP and MQTT. An invalid
// report is rejected before anything happens: no store, history, hint or
// broadcast. A valid one resolves its team first (the device hint), so the
// very first broadcast already reaches the owning team, then is stored,
// broadcast, logged, and run through the game modes.
func (s *Server) Ingest(trackerID string, r Report, source history.Source) (tracker.Position, error) {
	pos, err := r.Position(trackerID)
	if err != nil {
		return tracker.Position{}, err
	}
	s.Games.AutoAssignIfUnassigned(pos.TrackerID, r.Team)
	wentOnline := s.Store.Set(pos)
	s.Hub.BroadcastPosition(pos)
	s.record(pos, source, wentOnline)
	s.applyFog(pos)
	s.applyLocatoon(pos)
	return pos, nil
}
