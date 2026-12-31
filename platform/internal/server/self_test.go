package server

import (
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

func TestTheServerThatIBRAMENURunsOnIsRecognised(t *testing.T) {
	now := time.Unix(1798500000, 0)
	booted := now.Add(-4 * 24 * time.Hour)
	host := func(kernel string, bootedAt time.Time, macs ...string) hosts.Host {
		// The agent's report is a minute old.
		at := now.Add(-time.Minute)
		return hosts.Host{FactsAt: at.Unix(), Facts: &ops.SystemFacts{Kernel: kernel, UptimeSeconds: int64(at.Sub(bootedAt).Seconds()), MACs: macs}}
	}
	installed := machine{macs: []string{"bc:24:11:00:00:01"}, kernel: "6.12.0", bootedAt: booted}
	inDocker := machine{macs: []string{"02:42:ac:11:00:02"}, container: true, kernel: "6.12.0", bootedAt: booted}

	for _, test := range []struct {
		name string
		m    machine
		host hosts.Host
		want bool
	}{
		{"installed on the server", installed, host("6.12.0", booted, "aa:aa:aa:aa:aa:aa", "bc:24:11:00:00:01"), true},
		{"another server with the same kernel, started at the same time", installed, host("6.12.0", booted, "bc:24:11:00:00:02"), false},
		{"in Docker on the server", inDocker, host("6.12.0", booted.Add(time.Second), "bc:24:11:00:00:01"), true},
		{"in Docker, a container beside it that started later", inDocker, host("6.12.0", booted.Add(time.Hour), "bc:24:11:00:00:03"), false},
		{"in Docker, a server with another kernel", inDocker, host("6.8.0", booted, "bc:24:11:00:00:04"), false},
		{"a server that never reported", inDocker, hosts.Host{}, false},
		{"nothing known about this machine", machine{container: true}, host("", booted), false},
	} {
		if got := test.m.runsOn(test.host); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}

	// Reading this machine never fails, whatever it runs on.
	if m := thisMachine(now); m.kernel == "" && !m.bootedAt.IsZero() {
		t.Errorf("got a start time without a kernel: %+v", m)
	}
}
