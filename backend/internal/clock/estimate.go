package clock

import (
	"errors"
	"sort"
	"time"
)

// Sample contains four wall-clock timestamps from one exchange. Offset is
// server time minus client time. Durations retain their monotonic components
// when timestamps originate from time.Now in the same process.
type Sample struct {
	T1, T2, T3, T4 time.Time
}

func (s Sample) Measure() (rtt, offset time.Duration, err error) {
	if s.T1.IsZero() || s.T2.IsZero() || s.T3.IsZero() || s.T4.IsZero() {
		return 0, 0, errors.New("missing clock timestamp")
	}
	rtt = s.T4.Sub(s.T1) - s.T3.Sub(s.T2)
	if rtt < 0 || s.T3.Before(s.T2) {
		return 0, 0, errors.New("invalid clock exchange")
	}
	offset = (s.T2.Sub(s.T1) + s.T3.Sub(s.T4)) / 2
	return rtt, offset, nil
}

type Estimate struct {
	Offset, RTT, Uncertainty, Jitter time.Duration
	Samples                          int
}

// EstimateSamples uses the lowest-delay half of a bounded sample set. This
// simple estimator avoids treating asymmetric high-delay exchanges as truth.
func EstimateSamples(samples []Sample) (Estimate, error) {
	type measured struct{ rtt, offset time.Duration }
	values := make([]measured, 0, len(samples))
	for _, sample := range samples {
		rtt, offset, err := sample.Measure()
		if err != nil {
			return Estimate{}, err
		}
		values = append(values, measured{rtt, offset})
	}
	if len(values) == 0 {
		return Estimate{}, errors.New("no clock samples")
	}
	sort.Slice(values, func(i, j int) bool { return values[i].rtt < values[j].rtt })
	n := (len(values) + 1) / 2
	var sumRTT, sumOffset time.Duration
	for _, v := range values[:n] {
		sumRTT += v.rtt
		sumOffset += v.offset
	}
	mean := sumOffset / time.Duration(n)
	var maxDeviation time.Duration
	for _, v := range values[:n] {
		d := v.offset - mean
		if d < 0 {
			d = -d
		}
		if d > maxDeviation {
			maxDeviation = d
		}
	}
	return Estimate{Offset: mean, RTT: sumRTT / time.Duration(n), Uncertainty: values[0].rtt/2 + maxDeviation, Jitter: maxDeviation, Samples: n}, nil
}
