package desktop

import (
	"math"
	"strconv"
	"strings"
	"time"
)

const historyLimit = 15 * time.Minute

// Keep only aggregate samples. NaN represents a missing value, including the
// first rate after a counter reset. A missing value breaks the plotted line.
type metricSample struct {
	at             time.Time
	receive, send  float64
	latency, loss  float64
	online, direct float64
	partial        bool
}

type metricHistory struct {
	profile, epoch, instance string
	rx, tx                   uint64
	samples                  []metricSample
	missed                   bool
}

func summarize(s NetworkState, at time.Time) metricSample {
	m := metricSample{at: at, receive: math.NaN(), send: math.NaN(), online: float64(max(s.PeersTotal, len(s.Peers))), partial: s.PeersTruncated || s.PeersTotal > len(s.Peers)}
	var delays, losses int
	for _, peer := range s.Peers {
		if peer.Route == "p2p" {
			m.direct++
		}
		if (peer.LatencyKnown || peer.Latency > 0) && peer.Latency >= 0 && !math.IsInf(peer.Latency, 0) {
			delays++
			m.latency += (peer.Latency - m.latency) / float64(delays)
		}
		if peer.Protocol == "" && routeLabel(peer.Route) == "中继" {
			continue
		}
		if raw, ok := strings.CutSuffix(peer.Loss, "%"); ok {
			if val, err := strconv.ParseFloat(raw, 64); err == nil && val >= 0 && val <= 100 {
				losses++
				m.loss += val
			}
		}
	}
	if delays == 0 {
		m.latency = math.NaN()
	}
	if losses == 0 {
		m.loss = math.NaN()
	} else {
		m.loss /= float64(losses)
	}
	if m.partial {
		m.direct = math.NaN()
	}
	return m
}

// record runs on the window thread for every accepted Helper snapshot, even
// while viewing other pages. Refreshes and log events may repeat a sample.
func (h *metricHistory) record(id, epoch string, s NetworkState) bool {
	if s.ObservedState != "Running" {
		*h = metricHistory{}
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, s.SampledAt)
	if err != nil {
		h.missed = true
		return false
	}
	if h.profile != id || h.instance != s.Node.InstanceID || h.epoch != epoch {
		*h = metricHistory{profile: id, instance: s.Node.InstanceID, epoch: epoch}
	}
	m := summarize(s, at)
	if n := len(h.samples); n > 0 {
		last := h.samples[n-1].at
		dt := at.Sub(last)
		if dt <= time.Nanosecond {
			return false
		}
		if h.missed || dt > 30*time.Second {
			// Never draw a continuous line or a rate over missing observations.
			x := math.NaN()
			h.samples = append(h.samples, metricSample{at: last.Add(dt / 2), receive: x, send: x, online: x, direct: x, latency: x, loss: x})
		} else {
			if s.Traffic.RX >= h.rx {
				m.receive = float64(s.Traffic.RX-h.rx) / dt.Seconds()
			}
			if s.Traffic.TX >= h.tx {
				m.send = float64(s.Traffic.TX-h.tx) / dt.Seconds()
			}
		}
	}
	h.rx, h.tx, h.missed = s.Traffic.RX, s.Traffic.TX, false
	h.samples = append(h.samples, m)
	h.samples = h.recent(historyLimit)
	// Foreground sampling normally yields about 450 points in 15 minutes.
	if len(h.samples) > 512 {
		h.samples = h.samples[len(h.samples)-512:]
	}
	return true
}

func (h *metricHistory) recent(window time.Duration) []metricSample {
	points := h.samples
	if len(points) > 0 {
		cut := points[len(points)-1].at.Add(-window)
		for len(points) > 0 && points[0].at.Before(cut) {
			points = points[1:]
		}
	}
	return points
}

// Rates are computed independently before summing. Joining, restarting and
// leaving a network must never look like a burst of traffic on another one.
func (s *statistics) track(snapshot Snapshot) {
	if s.histories == nil {
		s.histories = make(map[string]*metricHistory)
	}
	for id := range s.histories {
		if n := snapshot.Networks[id]; id != "" && (n == nil || n.ObservedState != "Running") {
			delete(s.histories, id)
		}
	}
	var ps []Profile
	var rx, tx float64
	for id, n := range snapshot.Networks {
		if n == nil || n.ObservedState != "Running" {
			continue
		}
		ps = append(ps, Profile{ID: id})
		h := s.histories[id]
		if h == nil {
			h = &metricHistory{}
			s.histories[id] = h
		}
		h.record(id, snapshot.EventEpoch, *n)
		if len(h.samples) == 0 || h.missed {
			rx, tx = math.NaN(), math.NaN()
			continue
		}
		m := h.samples[len(h.samples)-1]
		rx += m.receive
		tx += m.send
	}
	if len(ps) == 0 {
		delete(s.histories, "")
		return
	}
	h := s.histories[""]
	if h == nil {
		h = &metricHistory{}
		s.histories[""] = h
	}
	total := aggregate(snapshot, ps)
	if h.record("", snapshot.EventEpoch, total) {
		m := &h.samples[len(h.samples)-1]
		m.receive, m.send = rx, tx
	}
}
