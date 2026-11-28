package sandboxd

import (
	"strings"
	"testing"
)

func TestRingKeepsEverythingUnderCapacity(t *testing.T) {
	r := newRing(8)
	_, _ = r.Write([]byte("abc"))
	_, _ = r.Write([]byte("def"))
	if got := string(r.Bytes()); got != "abcdef" {
		t.Fatalf("got %q", got)
	}
}

func TestRingKeepsTheTail(t *testing.T) {
	r := newRing(8)
	_, _ = r.Write([]byte("abcdefgh"))
	_, _ = r.Write([]byte("ij"))
	if got := string(r.Bytes()); got != "cdefghij" {
		t.Fatalf("got %q", got)
	}
}

func TestRingWriteLargerThanCapacity(t *testing.T) {
	r := newRing(8)
	n, err := r.Write([]byte(strings.Repeat("0123456789", 2)))
	if n != 20 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := string(r.Bytes()); got != "23456789" {
		t.Fatalf("got %q", got)
	}
	_, _ = r.Write([]byte("ab"))
	if got := string(r.Bytes()); got != "456789ab" {
		t.Fatalf("after a second write: got %q", got)
	}
}
