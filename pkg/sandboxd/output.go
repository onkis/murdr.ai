package sandboxd

import (
	"bytes"
	"io"
	"os"
	"sync"
)

const (
	// maxLineBytes is the longest line kept whole. A longer line is written in
	// pieces, so another stream's line can land inside it.
	maxLineBytes = 16 << 20
	// maxOutputBytes caps the combined output kept for one process.
	maxOutputBytes = 256 << 20
	// keepLineBuffer is the largest line buffer kept between lines.
	keepLineBuffer = 64 << 10
)

// truncationMarker is written once when a process passes maxOutputBytes.
const truncationMarker = "[sandboxd: output limit reached, further output dropped]\n"

// lineWriter cuts a byte stream into lines and passes each one, with its
// newline, to emit. Whole lines are what lets stdout and stderr share one
// combined file without a line of one landing inside a line of the other.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(line []byte)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			w.buf = append(w.buf, p...)
			if len(w.buf) >= maxLineBytes {
				w.flushLocked()
			}
			break
		}
		if len(w.buf) == 0 {
			w.emit(p[:i+1])
		} else {
			w.buf = append(w.buf, p[:i+1]...)
			w.flushLocked()
		}
		p = p[i+1:]
	}
	return n, nil
}

// Flush emits a last line that has no newline.
func (w *lineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushLocked()
}

func (w *lineWriter) flushLocked() {
	if len(w.buf) == 0 {
		return
	}
	w.emit(w.buf)
	if cap(w.buf) > keepLineBuffer {
		// One huge line must not pin its buffer for the life of the process.
		w.buf = nil
		return
	}
	w.buf = w.buf[:0]
}

// readTail returns at most limit bytes from the end of the file at path, and
// whether the beginning was left out.
func readTail(path string, limit int64) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	off := int64(0)
	if st.Size() > limit {
		off = st.Size() - limit
	}
	b, err := io.ReadAll(io.NewSectionReader(f, off, st.Size()-off))
	if err != nil {
		return "", false, err
	}
	return string(b), off > 0, nil
}
