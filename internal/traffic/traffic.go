package traffic

import (
	"context"
	"sync"
	"time"

	"github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/tunnel/statistic"
)

// Sample is one second of proxied throughput in bytes. A connection the
// kernel carries directly never contributes to it.
type Sample struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Snapshot is one view of the recorded proxy traffic history, oldest first.
type Snapshot struct {
	Samples   []Sample `json:"samples"`
	UpTotal   int64    `json:"up_total"`
	DownTotal int64    `json:"down_total"`
}

// historyLen is the number of one second samples the sampler keeps.
const historyLen = 600

// directOutbound is the name the kernel gives the adapter that reaches a
// destination without a proxy.
const directOutbound = "DIRECT"

// counter is the cumulative byte count of one live connection.
type counter struct {
	up   int64
	down int64
}

// liveConn is one connection of a single sampling pass.
type liveConn struct {
	id     string
	up     int64
	down   int64
	direct bool
}

// Sampler records the throughput of proxied connections once per second
// from the moment it starts, so a chart always has history ready when a
// client asks. It reads the kernel connection table instead of an
// interface counter, so traffic that goes out directly stays out.
type Sampler struct {
	mu        sync.Mutex
	samples   []Sample
	upTotal   int64
	downTotal int64
	last      map[string]counter
}

// New starts sampling in the background and stops when ctx is done.
func New(ctx context.Context) *Sampler {
	s := &Sampler{samples: make([]Sample, 0, historyLen), last: map[string]counter{}}
	go s.run(ctx)
	return s
}

// Snapshot returns a copy of the recorded history and the totals.
func (s *Sampler) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{
		Samples:   append([]Sample(nil), s.samples...),
		UpTotal:   s.upTotal,
		DownTotal: s.downTotal,
	}
}

// IsDirect reports whether a connection chain ends at the direct adapter.
func IsDirect(chain constant.Chain) bool {
	return chain.Last() == directOutbound
}

func (s *Sampler) run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sample()
		}
	}
}

// sample diffs the cumulative byte count of every live connection against
// the previous pass and keeps the part a proxied connection moved. A
// connection of the first pass only sets its baseline.
func (s *Sampler) sample() {
	live := collect()
	s.mu.Lock()
	defer s.mu.Unlock()
	sample := Sample{}
	next := make(map[string]counter, len(live))
	for _, c := range live {
		next[c.id] = counter{up: c.up, down: c.down}
		prev, ok := s.last[c.id]
		if !ok || c.direct {
			continue
		}
		sample.Up += max(c.up-prev.up, 0)
		sample.Down += max(c.down-prev.down, 0)
	}
	s.last = next
	s.upTotal += sample.Up
	s.downTotal += sample.Down
	s.samples = append(s.samples, sample)
	if len(s.samples) > historyLen {
		s.samples = s.samples[len(s.samples)-historyLen:]
	}
}

// collect reads the byte count and the chain of every live connection from
// the kernel connection table.
func collect() []liveConn {
	out := make([]liveConn, 0, 64)
	statistic.DefaultManager.Range(func(c statistic.Tracker) bool {
		info := c.Info()
		if info == nil {
			return true
		}
		out = append(out, liveConn{
			id:     c.ID(),
			up:     info.UploadTotal.Load(),
			down:   info.DownloadTotal.Load(),
			direct: IsDirect(info.Chain),
		})
		return true
	})
	return out
}
