package traffic

import (
	"context"
	"sync"
	"time"

	"github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/tunnel/statistic"
)

// Sample is the throughput of one sampling step in bytes, one pair for the
// connections a proxy carries and one pair for every connection.
type Sample struct {
	ProxyUp   int64 `json:"proxy_up"`
	ProxyDown int64 `json:"proxy_down"`
	AllUp     int64 `json:"all_up"`
	AllDown   int64 `json:"all_down"`
}

// Snapshot is one view of the recorded traffic history, oldest first.
type Snapshot struct {
	Samples      []Sample `json:"samples"`
	ProxyUpTotal int64    `json:"proxy_up_total"`
	ProxyDownTot int64    `json:"proxy_down_total"`
	AllUpTotal   int64    `json:"all_up_total"`
	AllDownTotal int64    `json:"all_down_total"`
}

// sampleStep is the interval between two samples.
const sampleStep = 250 * time.Millisecond

// historyLen is the number of samples the sampler keeps. The widest chart at
// the largest chart width asks for 400 of them, so 600 leave room to spare.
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

// Sampler records the throughput of both scopes on a fixed step from the
// moment it starts, so a chart always has history ready when a client asks. It
// reads the kernel connection table instead of an interface counter, so the
// two scopes split by the chain a connection took rather than by the traffic
// an interface carried.
type Sampler struct {
	mu        sync.Mutex
	samples   []Sample
	upTotal   int64
	downTotal int64
	allUp     int64
	allDown   int64
	last      map[string]counter
}

// New starts sampling in the background and stops when ctx is done.
func New(ctx context.Context) *Sampler {
	s := &Sampler{samples: make([]Sample, 0, historyLen), last: map[string]counter{}}
	go s.run(ctx)
	return s
}

// Snapshot returns a copy of the recorded history and the totals, limit
// trimming the history to its newest samples and a limit of 0 or less keeping
// all of them.
func (s *Sampler) Snapshot(limit int) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	samples := s.samples
	if limit > 0 && len(samples) > limit {
		samples = samples[len(samples)-limit:]
	}
	return Snapshot{
		Samples:      append([]Sample(nil), samples...),
		ProxyUpTotal: s.upTotal,
		ProxyDownTot: s.downTotal,
		AllUpTotal:   s.allUp,
		AllDownTotal: s.allDown,
	}
}

// IsDirect reports whether a connection chain ends at the direct adapter.
func IsDirect(chain constant.Chain) bool {
	return chain.Last() == directOutbound
}

func (s *Sampler) run(ctx context.Context) {
	ticker := time.NewTicker(sampleStep)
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

// sample diffs the cumulative byte count of every live connection against the
// previous pass, puts every difference in the all scope and the part a proxy
// carried in the proxy scope. A connection of the first pass only sets its
// baseline.
func (s *Sampler) sample() {
	live := collect()
	s.mu.Lock()
	defer s.mu.Unlock()
	sample := Sample{}
	next := make(map[string]counter, len(live))
	for _, c := range live {
		next[c.id] = counter{up: c.up, down: c.down}
		prev, ok := s.last[c.id]
		if !ok {
			continue
		}
		up := max(c.up-prev.up, 0)
		down := max(c.down-prev.down, 0)
		sample.AllUp += up
		sample.AllDown += down
		if c.direct {
			continue
		}
		sample.ProxyUp += up
		sample.ProxyDown += down
	}
	s.last = next
	s.upTotal += sample.ProxyUp
	s.downTotal += sample.ProxyDown
	s.allUp += sample.AllUp
	s.allDown += sample.AllDown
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
