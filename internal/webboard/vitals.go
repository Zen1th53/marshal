package webboard

import (
	"encoding/json"
	"net/http"
	"time"
)

// vitalsEvery is the shortest time between two vitals events.
var vitalsEvery = 5 * time.Second

// Vitals are the host gauges of System. They change all the time, so they
// are not in a frame's change key: a frame carries them as they were when
// it was built, and an open stream gets them as a small "vitals" event at
// most every vitalsEvery, only when one changed. The page shows them in the
// same place as the frame's own.
type Vitals struct {
	CPUPct  int `json:"cpuPct"`
	MemPct  int `json:"memPct"`
	DiskPct int `json:"diskPct"`
	TempC   int `json:"tempC"`
	// Bytes that change without a change of the percentages make no event of
	// their own: see publishVitals.
	Memory *Space `json:"memory,omitempty"`
	Disk   *Space `json:"disk,omitempty"`
}

func vitalsOf(s System) Vitals {
	return Vitals{CPUPct: s.CPUPct, MemPct: s.MemPct, DiskPct: s.DiskPct, TempC: s.TempC, Memory: s.Memory, Disk: s.Disk}
}

// shows reports that the figures a person reads differ: the percentages, the
// temperature, or whether a size is known at all.
func (v Vitals) shows(other Vitals) bool {
	return v.CPUPct != other.CPUPct || v.MemPct != other.MemPct || v.DiskPct != other.DiskPct || v.TempC != other.TempC ||
		(v.Memory == nil) != (other.Memory == nil) || (v.Disk == nil) != (other.Disk == nil)
}

// noteVitals keeps the gauges of the last frame built. Requires frameMu.
func (s *Server) noteVitals(v Vitals) {
	s.vitals, s.vitalsKnown = v, true
}

// publishVitals makes the last frame's gauges the next vitals event when
// they differ from the last event and at least vitalsEvery passed since
// it (*at). It reports whether the streams have a new event to send.
func (s *Server) publishVitals(at *time.Time) bool {
	now := time.Now()
	if now.Sub(*at) < vitalsEvery {
		return false
	}
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	if !s.vitalsKnown || (s.vitalsBody != nil && !s.vitals.shows(s.vitalsSent)) {
		return false
	}
	body, err := json.Marshal(s.vitals)
	if err != nil {
		return false
	}
	s.vitalsSent, s.vitalsBody = s.vitals, body
	s.vitalsSeq++
	*at = now
	return true
}

// publishedVitals is the last vitals event and its sequence number (0 for
// none yet).
func (s *Server) publishedVitals() (uint64, []byte) {
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	return s.vitalsSeq, s.vitalsBody
}

// writeVitals writes one Server-Sent Event carrying the host gauges. It has
// no id: the id of a stream is the frame it last sent.
func writeVitals(w http.ResponseWriter, body []byte) error {
	buf := make([]byte, 0, len(body)+32)
	buf = append(buf, "event: vitals\ndata: "...)
	buf = append(buf, body...)
	buf = append(buf, "\n\n"...)
	_, err := w.Write(buf)
	return err
}
