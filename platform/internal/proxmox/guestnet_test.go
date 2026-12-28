package proxmox_test

import (
	"reflect"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

func TestGuestAddresses(t *testing.T) {
	f := newFixture(t)
	added, err := f.service.Add(t.Context(), f.request())
	if err != nil {
		t.Fatal(err)
	}
	// Settings that are not addresses, and a guest without settings.
	f.fake.Configs[100]["net2"] = "virtio=not-an-address,bridge=vmbr0"
	f.fake.Configs[100]["description"] = "hwaddr=BC:24:11:00:00:99"

	all := f.service.AllGuestAddresses(t.Context(), false)
	got := map[int][]string{}
	for _, g := range all {
		if g.Connection != added.ID {
			t.Errorf("guest %d is on connection %d", g.Guest.ID, g.Connection)
		}
		got[g.Guest.ID] = g.MACs
	}
	want := map[int][]string{
		100: {"bc:24:11:2e:c5:4a", "bc:24:11:2e:c5:4b"},
		201: {"bc:24:11:aa:bb:01"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, g := range all {
		if g.Guest.ID == 100 && (g.Guest.Name != "docker" || g.Guest.Node != "pve1" || g.Guest.Kind != "vm") {
			t.Errorf("guest 100 is %+v", g.Guest)
		}
	}

	// The addresses are remembered: only the list of guests is read again.
	before := f.fake.Requests.Load()
	f.service.AllGuestAddresses(t.Context(), false)
	if asked := f.fake.Requests.Load() - before; asked != 1 {
		t.Errorf("a second look made %d requests, want 1", asked)
	}

	// A changed network is seen once the connection's addresses are forgotten.
	f.fake.Configs[201]["net0"] = "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:AA:BB:02"
	if again := f.service.AllGuestAddresses(t.Context(), false); len(again) == 0 || reflect.DeepEqual(addressesOf(again, 201), []string{"bc:24:11:aa:bb:02"}) {
		t.Errorf("the change showed before it was asked for: %v", again)
	}
	f.service.ForgetGuestNets(added.ID)
	if again := f.service.AllGuestAddresses(t.Context(), false); !reflect.DeepEqual(addressesOf(again, 201), []string{"bc:24:11:aa:bb:02"}) {
		t.Errorf("after forgetting, guest 201 has %v", addressesOf(again, 201))
	}

	// A server that stops answering leaves its guests out, without an error.
	f.fake.Close()
	f.service.ForgetGuestNets(added.ID)
	if gone := f.service.AllGuestAddresses(t.Context(), true); len(gone) != 0 {
		t.Errorf("a server that is off still has guests: %v", gone)
	}
}

func addressesOf(all []proxmox.GuestAddresses, guest int) []string {
	for _, g := range all {
		if g.Guest.ID == guest {
			return g.MACs
		}
	}
	return nil
}
