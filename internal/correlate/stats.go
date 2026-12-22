package correlate

import (
	"math"
	"sort"
)

func median(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	y := append([]float64(nil), x...)
	sort.Float64s(y)
	n := len(y)
	if n%2 == 1 {
		return y[n/2]
	}
	return (y[n/2-1] + y[n/2]) / 2
}

func mean(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	var s float64
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}

func mad(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	m := median(x)
	d := make([]float64, len(x))
	for i, v := range x {
		d[i] = math.Abs(v - m)
	}
	return median(d)
}

func stddev(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := mean(x)
	var s float64
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return math.Sqrt(s / float64(len(x)))
}

// robustZ returns the largest deviation from the median. MAD is the first
// choice. When more than half of the values are equal, which happens exactly
// in strong skew, MAD is zero; then the population standard deviation is used.
func robustZ(x []float64) (z float64, used string) {
	if len(x) < 2 {
		return 0, "none"
	}
	m := median(x)
	scale := 1.4826 * mad(x)
	used = "mad"
	if scale == 0 {
		scale = stddev(x)
		used = "stddev"
	}
	if scale == 0 {
		return 0, "none"
	}
	best := 0.0
	for _, v := range x {
		if d := math.Abs(v-m) / scale; d > best {
			best = d
		}
	}
	return best, used
}

func gini(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := mean(x)
	if m <= 0 {
		return 0
	}
	n := float64(len(x))
	var sum float64
	for _, a := range x {
		for _, b := range x {
			sum += math.Abs(a - b)
		}
	}
	return sum / (2 * n * n * m)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func topMean(x []float64, k int) float64 {
	if len(x) == 0 {
		return 0
	}
	if k > len(x) {
		k = len(x)
	}
	y := append([]float64(nil), x...)
	sort.Sort(sort.Reverse(sort.Float64Slice(y)))
	return mean(y[:k])
}
