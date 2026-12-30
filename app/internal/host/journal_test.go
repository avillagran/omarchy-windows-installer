package host

import "testing"

const one, two, three = "{11111111-2222-3333-4444-555555555555}", "{21111111-2222-3333-4444-555555555555}", "{31111111-2222-3333-4444-55555555555A}"

func TestTheJournalOnlyTakesGUIDs(t *testing.T) {
	good := Journal{WindowsGUID: one, ESPGUID: two}
	if err := good.check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "x'; Set-Content C:\\proof x; '", one + "'", one + "\n", "11111111-2222-3333-4444-555555555555"} {
		for _, j := range []Journal{{WindowsGUID: bad, ESPGUID: two}, {WindowsGUID: one, ESPGUID: bad}, {WindowsGUID: one, ESPGUID: two, StagingGUID: bad}} {
			if j.StagingGUID == "" && bad == "" && j.WindowsGUID != "" && j.ESPGUID != "" {
				continue // no setup partition yet
			}
			if j.check() == nil {
				t.Errorf("accepted %+v", j)
			}
		}
	}
}

func TestARemovalOnlyContinuesWithItsOwnPartitions(t *testing.T) {
	r, now := removal{Disk: 0, WindowsGUID: one, End: 9, Parts: []string{two, three}}, ready()
	now.C.GUID = one
	rest := func(guids ...string) *Installed {
		found := &Installed{}
		for _, g := range guids {
			found.Parts = append(found.Parts, Partition{GUID: g})
		}
		return found
	}
	if !r.covers(now, nil) || !r.covers(now, rest(two)) || !r.covers(now, rest(two, three)) {
		t.Error("should continue")
	}
	if r.covers(now, rest(one)) || r.covers(now, rest(two, one)) {
		t.Error("would delete another Omarchy")
	}
	now.C.GUID = two
	if r.covers(now, nil) {
		t.Error("another Windows")
	}
}
