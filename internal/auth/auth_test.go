package auth

import "testing"

func TestGenerateToken(t *testing.T) {
	a, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 64 || a == b {
		t.Fatalf("tokens must be 64 hex chars and unique: %q %q", a, b)
	}
	if !Equal(a, a) || Equal(a, b) || Equal(a, "") {
		t.Fatal("Equal has the wrong truth table")
	}
}

func TestParseBearer(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"Bearer abc", "abc", true},
		{"bearer   abc ", "abc", true},
		{"Basic abc", "", false},
		{"Bearer", "", false},
		{"Bearer a b", "", false},
		{"", "", false},
	} {
		got, ok := ParseBearer(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseBearer(%q) = %q,%v", tc.in, got, ok)
		}
	}
}
