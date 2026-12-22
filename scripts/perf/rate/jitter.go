package rate

import "time"

// Variation measures consecutive end-to-end request latency changes within
// each connection before the sample is sorted. It never joins two streams.
func Variation(samples []time.Duration, workers int) (sum time.Duration, pairs int) {
	if workers <= 0 || len(samples) < workers*2 {
		return 0, 0
	}
	for i := range workers {
		part := samples[i*len(samples)/workers : (i+1)*len(samples)/workers]
		for j := 1; j < len(part); j++ {
			d := part[j] - part[j-1]
			if d < 0 {
				d = -d
			}
			sum += d
			pairs++
		}
	}
	return sum, pairs
}
