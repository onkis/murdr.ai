package cronjobs

import "testing"

// A job that panics must not end the process: the process also serves HTTP.
func TestSafelyContainsPanic(t *testing.T) {
	ran := false
	safely("boom", func() {
		ran = true
		panic("boom")
	})
	if !ran {
		t.Fatal("the job did not run")
	}
}

func TestSafelyRunsJob(t *testing.T) {
	ran := false
	safely("ok", func() { ran = true })
	if !ran {
		t.Fatal("the job did not run")
	}
}
