package store

import "testing"

// A device away for 90 days is unpaired: its token stops working, and hc devices no longer lists it.
func TestAnIdleDeviceIsUnpaired(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, name := range []string{"phone", "tablet"} {
		if err := st.PairDevice(name, name+"-token"); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * 3600.0
	if _, err := st.Exec("UPDATE devices SET created_at = ?, last_seen = ? WHERE name = 'phone'", Now()-200*day, Now()-89*day); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Exec("UPDATE devices SET last_seen = ? WHERE name = 'tablet'", Now()-91*day); err != nil {
		t.Fatal(err)
	}
	if name, err := st.DeviceByToken("phone-token"); err != nil || name != "phone" {
		t.Errorf("phone, seen 89 days ago: %q, %v", name, err)
	}
	if name, err := st.DeviceByToken("tablet-token"); err != nil || name != "" {
		t.Errorf("tablet, seen 91 days ago: %q, %v", name, err)
	}
	if all, err := st.Devices(); err != nil || len(all) != 1 || all[0].Name != "phone" {
		t.Errorf("devices %v, %v", all, err)
	}
}
