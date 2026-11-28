package sandboxd

// ring keeps the last bytes written to it, up to a fixed capacity. A terminal
// uses one for its scrollback, so its output never grows in memory.
type ring struct {
	buf []byte
	// next is where the next byte goes.
	next int
	full bool
}

func newRing(capacity int) *ring { return &ring{buf: make([]byte, capacity)} }

// Write never fails.
func (r *ring) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= len(r.buf) {
		copy(r.buf, p[len(p)-len(r.buf):])
		r.next, r.full = 0, true
		return n, nil
	}
	c := copy(r.buf[r.next:], p)
	if c < len(p) {
		copy(r.buf, p[c:])
		r.full = true
	}
	r.next = (r.next + len(p)) % len(r.buf)
	if r.next == 0 {
		r.full = true
	}
	return n, nil
}

// Bytes returns a copy of the contents, oldest byte first.
func (r *ring) Bytes() []byte {
	if !r.full {
		return append([]byte(nil), r.buf[:r.next]...)
	}
	out := make([]byte, 0, len(r.buf))
	out = append(out, r.buf[r.next:]...)
	return append(out, r.buf[:r.next]...)
}
