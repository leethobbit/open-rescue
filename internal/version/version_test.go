package version

import "testing"

func TestString(t *testing.T) {
	cases := []struct {
		in   Info
		want string
	}{
		{Info{Number: "1.2.3"}, "v1.2.3"},
		{Info{Number: "1.2.3", Commit: "abc1234"}, "v1.2.3 (abc1234)"},
		{Info{Number: "1.2.3", Commit: "abc1234", Modified: true}, "v1.2.3 (abc1234, modified)"},
		{Info{Number: "1.2.3", Modified: true}, "v1.2.3 (modified)"},
	}
	for _, c := range cases {
		if got := c.in.String(); got != c.want {
			t.Errorf("%+v.String() = %q, want %q", c.in, got, c.want)
		}
	}
	if Get().Number != Number {
		t.Errorf("Get().Number = %q, want %q", Get().Number, Number)
	}
}
