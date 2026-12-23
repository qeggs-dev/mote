package version

import "testing"

func TestProtocolStringAndParse(t *testing.T) {
	p := Protocol{Major: 2, Minor: 10, Patch: 3}
	if got := p.String(); got != "2.10.3" {
		t.Fatalf("String() = %q", got)
	}
	got, err := ParseProtocol(" 2.10.3 ")
	if err != nil || got != p {
		t.Fatalf("ParseProtocol = %v, %v", got, err)
	}
	for _, in := range []string{"", "1", "1.2", "1.2.3.4", "a.1.2", "1..2", "-1.0.0"} {
		if _, err := ParseProtocol(in); err == nil {
			t.Errorf("ParseProtocol(%q) accepted an invalid value", in)
		}
	}
}

func TestCompatible(t *testing.T) {
	base := Protocol{Major: 1, Minor: 2, Patch: 0}
	cases := []struct {
		name   string
		host   Protocol
		client Protocol
		ok     bool
	}{
		{"same", base, base, true},
		{"newer host minor", Protocol{1, 3, 0}, base, true},
		{"patch ignored", Protocol{1, 2, 9}, Protocol{1, 2, 1}, true},
		{"older host minor", Protocol{1, 1, 9}, base, false},
		{"major differs", Protocol{2, 0, 0}, base, false},
		{"older host minor than patch-only client upgrade", Protocol{0, 1, 9}, Protocol{0, 2, 0}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Compatible(tc.host, tc.client)
			if (err == nil) != tc.ok {
				t.Fatalf("Compatible(%s, %s) err=%v, want ok=%v", tc.host, tc.client, err, tc.ok)
			}
		})
	}
}
