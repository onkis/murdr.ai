package llmproxy

import (
	"bufio"
	"bytes"
)

// splitSSEEvents is a bufio.SplitFunc that yields one SSE event per Scan.
// SSE events are terminated by a blank line (\n\n or \r\n\r\n).
func splitSSEEvents(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.Index(data, []byte("\n\n")); i >= 0 {
		return i + 2, data[:i], nil
	}
	if i := bytes.Index(data, []byte("\r\n\r\n")); i >= 0 {
		return i + 4, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// parseSSEEvent extracts the last `event:` name and the concatenated `data:`
// lines from a single event block. Returns ("", nil) for keep-alive comments.
func parseSSEEvent(block []byte) (string, []byte) {
	var eventName string
	var dataBuf bytes.Buffer

	for _, line := range bytes.Split(block, []byte{'\n'}) {
		line = bytes.TrimRight(line, "\r")
		if len(line) == 0 || line[0] == ':' {
			continue
		}
		if v, ok := trimPrefix(line, []byte("event:")); ok {
			eventName = string(bytes.TrimSpace(v))
			continue
		}
		if v, ok := trimPrefix(line, []byte("data:")); ok {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.Write(bytes.TrimSpace(v))
		}
	}
	return eventName, dataBuf.Bytes()
}

func trimPrefix(s, prefix []byte) ([]byte, bool) {
	if !bytes.HasPrefix(s, prefix) {
		return nil, false
	}
	return s[len(prefix):], true
}

// sseWalker provides a bufio-based SSE event iterator. Currently only used by
// tests; proxy.go does its own scanner inline because it also needs to forward
// raw bytes per event.
type sseWalker struct {
	buf *bufio.Scanner
}

func newSSEWalker(r *bufio.Reader) *sseWalker {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitSSEEvents)
	return &sseWalker{buf: sc}
}

// writeSSEEvent writes one SSE event block and flushes. The event: line is
// emitted only when name is non-empty (OpenAI chat completions are data-only;
// Anthropic and the Responses API name their events). Rewritten events lose
// any id:/retry: lines the original carried — neither provider sends them.
func writeSSEEvent(w *bufio.Writer, name string, data []byte) error {
	if name != "" {
		if _, err := w.WriteString("event: " + name + "\n"); err != nil {
			return err
		}
	}
	if _, err := w.WriteString("data: "); err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if _, err := w.WriteString("\n\n"); err != nil {
		return err
	}
	return w.Flush()
}
