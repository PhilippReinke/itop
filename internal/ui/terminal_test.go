package ui

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRestoreTerminalBlockingMode(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "terminal")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	fd := file.Fd()
	for _, nonblocking := range []bool{false, true} {
		if err := unix.SetNonblock(int(fd), nonblocking); err != nil {
			t.Fatal(err)
		}
		restore, err := saveBlockingMode(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.SetNonblock(int(fd), !nonblocking); err != nil {
			t.Fatal(err)
		}
		if err := restore(); err != nil {
			t.Fatal(err)
		}
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := flags&unix.O_NONBLOCK != 0; got != nonblocking {
			t.Fatalf("restored nonblocking = %v, want %v", got, nonblocking)
		}
	}
}
