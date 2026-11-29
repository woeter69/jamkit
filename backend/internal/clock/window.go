package clock

import (
	"errors"
	"math"
	"sort"
	"time"
)

const (
	MaxSamples        = 16
	ProbeTimeout      = 2 * time.Second
	EstimateLifetime  = 10 * time.Second
	DriftAllowancePPM = 200
)

var (
	ErrEpoch         = errors.New("clock identity changed")
	ErrProbe         = errors.New("unexpected or expired clock probe")
	ErrStaleEstimate = errors.New("clock estimate unavailable or stale")
	ErrClockRange    = errors.New("clock arithmetic out of range")
)

type Exchange struct{ T1, T2, T3, T4 int64 }

func subtract(a, b int64) (int64, error) {
	if (b > 0 && a < math.MinInt64+b) || (b < 0 && a > math.MaxInt64+b) {
		return 0, ErrClockRange
	}
	return a - b, nil
}

// midpoint avoids adding two potentially large timestamps. Rounding down by
// at most a nanosecond is covered by the estimator's quantization allowance.
func midpoint(a, b int64) int64 { return (a & b) + ((a ^ b) >> 1) }
func (e Exchange) Measure() (rtt, offset time.Duration, err error) {
	if e.T2 < 0 || e.T3 < 0 {
		return 0, 0, ErrProbe
	}
	local, err := subtract(e.T4, e.T1)
	if err != nil {
		return 0, 0, err
	}
	server, err := subtract(e.T3, e.T2)
	if err != nil {
		return 0, 0, err
	}
	if local < 0 || server < 0 || server > local || local > int64(ProbeTimeout) {
		return 0, 0, ErrProbe
	}
	a, err := subtract(e.T2, e.T1)
	if err != nil {
		return 0, 0, err
	}
	b, err := subtract(e.T3, e.T4)
	if err != nil {
		return 0, 0, err
	}
	return time.Duration(local - server), time.Duration(midpoint(a, b)), nil
}

type Probe struct {
	ID   uint64
	Sent int64
}

// Window is owned by one client event loop. Reset invalidates samples and the
// pending exchange, while preserving the probe counter across resampling.
type Window struct {
	epoch    string
	sequence uint64
	pending  *Probe
	samples  []Exchange
}

func (w *Window) Reset(epoch string) { w.epoch = epoch; w.pending = nil; w.samples = nil }
func (w *Window) Begin(now int64) (Probe, error) {
	if w.epoch == "" {
		return Probe{}, ErrEpoch
	}
	if w.pending != nil {
		age, err := subtract(now, w.pending.Sent)
		if err != nil || age < 0 {
			return Probe{}, ErrProbe
		}
		if age <= int64(ProbeTimeout) {
			return Probe{}, ErrProbe
		}
	}
	if w.sequence == math.MaxUint64 {
		return Probe{}, ErrClockRange
	}
	w.sequence++
	probe := Probe{w.sequence, now}
	w.pending = &probe
	return probe, nil
}
func (w *Window) Accept(epoch string, id uint64, e Exchange) error {
	if epoch != w.epoch || epoch == "" {
		return ErrEpoch
	}
	if w.pending == nil || id != w.pending.ID || e.T1 != w.pending.Sent {
		return ErrProbe
	}
	w.pending = nil
	if _, _, err := e.Measure(); err != nil {
		return err
	}
	w.samples = append(w.samples, e)
	if len(w.samples) > MaxSamples {
		copy(w.samples, w.samples[len(w.samples)-MaxSamples:])
		w.samples = w.samples[:MaxSamples]
	}
	return nil
}
func (w *Window) Count() int    { return len(w.samples) }
func (w *Window) Pending() bool { return w.pending != nil }
func (w *Window) Estimate(now int64) (Estimate, error) {
	type value struct {
		rtt, offset time.Duration
		age         int64
	}
	values := make([]value, 0, len(w.samples))
	for _, sample := range w.samples {
		age, err := subtract(now, sample.T4)
		if err != nil || age < 0 {
			return Estimate{}, ErrStaleEstimate
		}
		if age > int64(EstimateLifetime) {
			continue
		}
		rtt, offset, err := sample.Measure()
		if err != nil {
			return Estimate{}, err
		}
		values = append(values, value{rtt, offset, age})
	}
	if len(values) == 0 {
		return Estimate{}, ErrStaleEstimate
	}
	sort.Slice(values, func(i, j int) bool { return values[i].rtt < values[j].rtt })
	n := (len(values) + 1) / 2
	var quotients, remainders int64
	var sumRTT, maxAge int64
	for _, v := range values[:n] {
		quotients += int64(v.offset) / int64(n)
		remainders += int64(v.offset) % int64(n)
		sumRTT += int64(v.rtt)
		if v.age > maxAge {
			maxAge = v.age
		}
	}
	mean := quotients + remainders/int64(n)
	var deviation, maxRTT int64
	for _, v := range values[:n] {
		delta, err := subtract(int64(v.offset), mean)
		if err != nil || delta == math.MinInt64 {
			return Estimate{}, ErrClockRange
		}
		if delta < 0 {
			delta = -delta
		}
		if delta > deviation {
			deviation = delta
		}
		if int64(v.rtt) > maxRTT {
			maxRTT = int64(v.rtt)
		}
	}
	aging := maxAge * DriftAllowancePPM / 1_000_000
	if deviation > math.MaxInt64-maxRTT/2-aging-1 {
		return Estimate{}, ErrClockRange
	}
	return Estimate{Offset: time.Duration(mean), RTT: time.Duration(sumRTT / int64(n)), Uncertainty: time.Duration(maxRTT/2 + deviation + aging + 1), Jitter: time.Duration(deviation), Samples: n}, nil
}

func (e Estimate) ServerTime(local int64) (int64, error) {
	offset := int64(e.Offset)
	if (offset > 0 && local > math.MaxInt64-offset) || (offset < 0 && local < math.MinInt64-offset) {
		return 0, ErrClockRange
	}
	result := local + offset
	if result < 0 {
		return 0, ErrClockRange
	}
	return result, nil
}

func (w *Window) FreshCount(now int64) int {
	count := 0
	for _, sample := range w.samples {
		age, err := subtract(now, sample.T4)
		if err == nil && age >= 0 && age <= int64(EstimateLifetime) {
			count++
		}
	}
	return count
}
