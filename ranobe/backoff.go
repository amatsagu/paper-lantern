package ranobe

import (
	"math/rand/v2"
	"time"
)

// BackoffDelay returns an exponentially growing delay for a retry attempt:
// base*2^attempt with full jitter, i.e. a random value in [d/2, 3d/2).
func BackoffDelay(base time.Duration, attempt int) time.Duration {
	d := base
	for i := 0; i < attempt && d > 0; i++ {
		d *= 2
		if d > time.Hour { // cap, never back off for more than an hour
			d = time.Hour
			break
		}
	}
	if d <= 0 {
		return 0
	}
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(d)))
}
