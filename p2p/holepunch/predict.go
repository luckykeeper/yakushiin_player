package holepunch

import (
	"math/rand"
	"time"
)

const (
	easySymSpan        = 50
	easySymPairSpan    = 20
	symSocketCount     = 84
	easySymSocketCount = 25
	hardScanBatch      = 512
	maxTargets         = 4096
)

var (
	initialInterval = 50 * time.Millisecond
	maxInterval     = 500 * time.Millisecond
)

func clampPort(p int) int {
	if p < 1 {
		return 1
	}
	if p > 65535 {
		return 65535
	}
	return p
}

func dedupPorts(in []int) []int {
	seen := make(map[int]bool, len(in))
	out := make([]int, 0, len(in))
	for _, p := range in {
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func easySymPredict(base, span int) []int {
	if span < 1 {
		return nil
	}
	out := make([]int, 0, span*2)
	for i := span; i >= 1; i-- {
		out = append(out, clampPort(base-i))
	}
	for i := 1; i <= span; i++ {
		out = append(out, clampPort(base+i))
	}
	return dedupPorts(out)
}

func shuffledPorts(rng *rand.Rand, count int) []int {
	ports := make([]int, 65535)
	for i := range ports {
		ports[i] = i + 1
	}
	rng.Shuffle(len(ports), func(i, j int) { ports[i], ports[j] = ports[j], ports[i] })
	if count > 0 && count < len(ports) {
		return ports[:count]
	}
	return ports
}

func consecutivePorts(base, count int) []int {
	if count < 0 {
		count = 0
	}
	out := make([]int, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, clampPort(base+i))
	}
	return dedupPorts(out)
}

func withBase(ports []int, base int, limit int) []int {
	out := make([]int, 0, len(ports)+1)
	seen := map[int]bool{base: true}
	out = append(out, base)
	for _, p := range ports {
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func indexOfPort(ports []int, port int) int {
	for i, p := range ports {
		if p == port {
			return i
		}
	}
	return -1
}

func nextInterval(d time.Duration) time.Duration {
	d *= 2
	if d > maxInterval {
		d = maxInterval
	}
	return d
}
