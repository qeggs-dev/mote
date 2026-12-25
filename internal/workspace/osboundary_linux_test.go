//go:build linux

package workspace

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestLandlockHandledMaskTracksABI(t *testing.T) {
	m1 := landlockHandledMask(1)
	if m1&unix.LANDLOCK_ACCESS_FS_REFER != 0 || m1&unix.LANDLOCK_ACCESS_FS_TRUNCATE != 0 {
		t.Fatalf("ABI1 mask unexpectedly includes newer rights: %#x", m1)
	}
	m2 := landlockHandledMask(2)
	if m2&unix.LANDLOCK_ACCESS_FS_REFER == 0 || m2&unix.LANDLOCK_ACCESS_FS_TRUNCATE != 0 {
		t.Fatalf("ABI2 mask wrong: %#x", m2)
	}
	m3 := landlockHandledMask(3)
	if m3&unix.LANDLOCK_ACCESS_FS_REFER == 0 || m3&unix.LANDLOCK_ACCESS_FS_TRUNCATE == 0 {
		t.Fatalf("ABI3 mask wrong: %#x", m3)
	}
}
