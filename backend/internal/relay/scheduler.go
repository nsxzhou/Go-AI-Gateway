package relay

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"
)

// orderWeightedCandidates groups pre-sorted (by Route.Priority asc) targets by priority tier,
// samples without replacement proportional to Route.Weight inside each tier, and deduplicates by ChannelID.
func orderWeightedCandidates(targets []UpstreamTarget, rngInt64 func(n int64) int64) []UpstreamTarget {
	if len(targets) == 0 {
		return nil
	}
	if rngInt64 == nil {
		rngInt64 = rand.Int64N
	}

	seenChannels := make(map[uuid.UUID]struct{}, len(targets))
	ordered := make([]UpstreamTarget, 0, len(targets))

	for i := 0; i < len(targets); {
		tierPriority := targets[i].Route.Priority
		j := i + 1
		for j < len(targets) && targets[j].Route.Priority == tierPriority {
			j++
		}

		pool := make([]UpstreamTarget, 0, j-i)
		for k := i; k < j; k++ {
			t := targets[k]
			if t.ChannelID != uuid.Nil {
				if _, dup := seenChannels[t.ChannelID]; dup {
					continue
				}
				seenChannels[t.ChannelID] = struct{}{}
			}
			pool = append(pool, t)
		}

		for len(pool) > 0 {
			var totalWeight int64
			for _, c := range pool {
				totalWeight += effectiveRouteWeight(c.Route.Weight)
			}
			pick := rngInt64(totalWeight)
			if pick < 0 {
				pick = 0
			} else if pick >= totalWeight {
				pick = totalWeight - 1
			}

			var acc int64
			chosenIdx := len(pool) - 1
			for idx, c := range pool {
				acc += effectiveRouteWeight(c.Route.Weight)
				if pick < acc {
					chosenIdx = idx
					break
				}
			}

			ordered = append(ordered, pool[chosenIdx])
			pool[chosenIdx] = pool[len(pool)-1]
			pool = pool[:len(pool)-1]
		}

		i = j
	}
	return ordered
}

func effectiveRouteWeight(w int32) int64 {
	if w <= 0 {
		return 1
	}
	return int64(w)
}

func jitteredBackoff(retryNum int, base, maxBackoff time.Duration, randFloat func() float64) time.Duration {
	if retryNum <= 0 || base <= 0 || maxBackoff <= 0 {
		return 0
	}
	if randFloat == nil {
		randFloat = rand.Float64
	}
	capDur := base
	for i := 1; i < retryNum && capDur < maxBackoff; i++ {
		if capDur > maxBackoff/2 {
			capDur = maxBackoff
			break
		}
		capDur *= 2
	}
	if capDur > maxBackoff {
		capDur = maxBackoff
	}
	f := randFloat()
	if f < 0 {
		f = 0
	} else if f > 1 {
		f = 1
	}
	return time.Duration(float64(capDur) * f)
}

func sleepWithContextAndDrain(ctx context.Context, drainCh <-chan struct{}, d time.Duration) error {
	if drainCh != nil {
		select {
		case <-drainCh:
			return NewGatewayError(503, ErrTypeServer, ErrCodeServerDraining, "gateway is shutting down")
		default:
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-drainCh:
		return NewGatewayError(503, ErrTypeServer, ErrCodeServerDraining, "gateway is shutting down")
	case <-ctx.Done():
		return ctx.Err()
	}
}
