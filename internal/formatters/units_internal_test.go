package formatters

import "testing"

func TestUnits(t *testing.T) {
	for _, check := range []struct{ name, got, want string }{
		{"pace from m/s", Pace(2.9).(string), "5:45"},
		{"pace rounds 59.6 s up to the next minute", Pace(1000.0 / 359.6).(string), "6:00"},
		{"h:mm:ss under an hour", Clock(3005.6), "0:50:06"},
		{"h:mm:ss over an hour", Clock(3723), "1:02:03"},
		{"sleep keeps its seconds", Clock(27029), "7:30:29"},
	} {
		if check.got != check.want {
			t.Errorf("%s: got %q, want %q", check.name, check.got, check.want)
		}
	}
	if got := Kilometres(10123.4); got != 10.12 {
		t.Errorf("km 2 decimals: got %v, want 10.12", got)
	}
	if got := Pace(0); got != nil {
		t.Errorf("pace at standstill: got %v, want none", got)
	}
}
