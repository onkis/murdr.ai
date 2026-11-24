package blaxelagent

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestScanStreamLogs_LargeLine prevents a recurrence of the "bufio.Scanner: token too long" error.
// The stream must keep one opencode JSON line that exceeds the default 64 KiB SDK scanner limit.
func TestScanStreamLogs_LargeLine(t *testing.T) {
	for _, size := range []int{64<<10 + 1, 1 << 20} { // The sizes are more than 64 KiB and exactly 1 MiB.
		big := strings.Repeat("x", size)
		var got []string
		var streamErr error
		scanStreamLogs(strings.NewReader(big+"\n"), nil, blaxelStreamOptions{
			OnLog:   func(l string) { got = append(got, l) },
			OnError: func(e error) { streamErr = e },
		})
		if streamErr != nil {
			t.Fatalf("size %d: unexpected stream error: %v", size, streamErr)
		}
		if len(got) != 1 {
			t.Fatalf("size %d: got %d lines, want 1", size, len(got))
		}
		if len(got[0]) != size {
			t.Fatalf("size %d: line truncated to %d bytes", size, len(got[0]))
		}
	}
}

// TestScanStreamLogs_BeyondCapErrors checks the limit that the GetLogs replay fallback uses.
// A line larger than streamLineCap causes a scanner error. The scanner emits no partial line, so recoverViaReplay can get the transcript again.
func TestScanStreamLogs_BeyondCapErrors(t *testing.T) {
	big := strings.Repeat("x", streamLineCap+1)
	var got []string
	var streamErr error
	scanStreamLogs(strings.NewReader(big+"\n"), nil, blaxelStreamOptions{
		OnLog:   func(l string) { got = append(got, l) },
		OnError: func(e error) { streamErr = e },
	})
	if streamErr == nil {
		t.Fatal("want a token-too-long error for a line beyond streamLineCap, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("want no lines emitted past the cap, got %d", len(got))
	}
}

// TestScanStreamLogs_PrefixesAndKeepalive checks that transport prefixes match SDK StreamLogs behavior.
// The scanner removes stdout: and stderr: prefixes. It also removes [keepalive] heartbeats.
func TestScanStreamLogs_PrefixesAndKeepalive(t *testing.T) {
	in := "stdout:hello\n[keepalive]\nstderr:oops\nplain\n"
	var got []string
	scanStreamLogs(strings.NewReader(in), nil, blaxelStreamOptions{
		OnLog: func(l string) { got = append(got, l) },
	})
	want := []string{"hello", "oops", "plain"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

// TestScanStreamLogs_CancelledSuppressesError checks that a read error after Close() does not cause a stream failure when cancelled()==true.
func TestScanStreamLogs_CancelledSuppressesError(t *testing.T) {
	var streamErr error
	scanStreamLogs(errReader{}, func() bool { return true }, blaxelStreamOptions{
		OnError: func(e error) { streamErr = e },
	})
	if streamErr != nil {
		t.Fatalf("cancelled stream should not report an error, got %v", streamErr)
	}
}
