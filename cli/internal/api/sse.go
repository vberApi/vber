package api

import (
	"bufio"
	"bytes"
	"io"
)

// SSEReader yields the data payloads of a server-sent event stream.
type SSEReader struct {
	sc *bufio.Scanner
}

// NewSSEReader wraps a stream body.
func NewSSEReader(r io.Reader) *SSEReader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	return &SSEReader{sc: sc}
}

// Next returns the next event's data (multi-line data joined with "\n"). It returns io.EOF at the
// end of the stream or after the terminating "[DONE]" event.
func (s *SSEReader) Next() ([]byte, error) {
	var data []byte
	have := false
	for s.sc.Scan() {
		line := s.sc.Bytes()
		if len(line) == 0 {
			if have {
				if bytes.Equal(data, []byte("[DONE]")) {
					return nil, io.EOF
				}
				return data, nil
			}
			continue
		}
		if line[0] == ':' {
			continue // comment / keep-alive
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		if string(field) != "data" {
			continue
		}
		if have {
			data = append(data, '\n')
		}
		data = append(data, value...)
		have = true
	}
	if err := s.sc.Err(); err != nil {
		return nil, err
	}
	if have && !bytes.Equal(data, []byte("[DONE]")) {
		return data, nil
	}
	return nil, io.EOF
}
