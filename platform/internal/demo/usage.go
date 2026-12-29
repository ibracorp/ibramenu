package demo

import (
	"context"
	"hash/fnv"
	"math"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/usage"
)

// pastWeek makes up a week of usage that ends at what the made-up servers
// report now, so that the graphs have a shape from the first minute. From
// then on IBRAMENU measures the stand-ins like real servers.
func pastWeek(ctx context.Context, p Parts, now time.Time) error {
	current, _, _, err := usage.Collect(ctx, p.Hosts, p.Proxmox, now)
	if err != nil {
		return err
	}
	var times []time.Time
	for at := now.Add(-usage.Keep).Truncate(usage.Every); !at.After(now); at = at.Add(usage.Every) {
		times = append(times, at)
	}
	// A number from 0 to 1 that differs for each server, so that no two graphs look alike.
	shapes := make([]float64, len(current))
	for i, r := range current {
		seed := fnv.New32a()
		seed.Write([]byte(r.Kind + r.Ref + r.Name))
		shapes[i] = float64(seed.Sum32()%1000) / 1000
	}
	return p.Usage.Record(ctx, times, func(at time.Time) []usage.Reading {
		readings := make([]usage.Reading, len(current))
		for i, r := range current {
			shape := shapes[i]
			ago := now.Sub(at).Hours()
			// The made-up past meets the present over the last two hours.
			blend := min(ago/2, 1)
			day := math.Sin((float64(at.Unix()%86400)/86400 + shape) * 2 * math.Pi)
			quick := math.Sin(float64(at.Unix())/1700+shape*40) * math.Sin(float64(at.Unix())/470+shape*90)
			// A busy quarter of an hour every night, as from a backup job.
			night := 0.0
			if minute := (at.Unix()/60 + int64(shape*240)) % 1440; minute < 15 {
				night = 1
			}
			r.CPU = moved(r.CPU, blend*(0.45*day+0.35*quick+2.5*night))
			r.Memory = moved(r.Memory, blend*(0.06*day+0.03*quick))
			// Disks fill up slowly.
			r.Disk = moved(r.Disk, -blend*0.012*ago/24)
			readings[i] = r
		}
		return readings
	})
}

// moved changes a part by a share of itself, and keeps it between a little and all.
func moved(part, by float64) float64 {
	if math.IsNaN(part) {
		return part
	}
	return min(max(part*(1+by), 0.002), 0.99)
}
