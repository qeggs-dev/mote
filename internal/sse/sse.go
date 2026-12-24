// Package sse implements a small Server-Sent Events reader shared by the LLM
// providers and the API client. It accepts arbitrary network chunking, LF or
// CRLF line endings, comment lines and multi-line data fields.
package sse

import (
	"bufio"
	"io"
	"strings"
)

// Event is one dispatched Server-Sent Event. Data has trailing newlines removed
// and multi-line data fields joined with a single newline.
type Event struct {
	Name string
	Data string
	ID   string
}

const maxLineBytes = 4 << 20

// Reader parses an SSE byte stream into events.
type Reader struct {
	sc   *bufio.Scanner
	done bool
}

// NewReader returns a Reader over r.
func NewReader(r io.Reader) *Reader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	return &Reader{sc: sc}
}

// Next returns the next event. It returns io.EOF after the stream ends.
// A final event without a terminating blank line is still dispatched so
// servers that close right after a [DONE] data line behave predictably.
func (r *Reader) Next() (Event, error) {
	if r.done {
		return Event{}, io.EOF
	}
	var ev Event
	var data []string
	haveData := false
	for r.sc.Scan() {
		line := strings.TrimSuffix(r.sc.Text(), "\r")
		if line == "" {
			if haveData {
				ev.Data = strings.Join(data, "\n")
				return ev, nil
			}
			ev = Event{}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			field = line
			value = ""
		} else if strings.HasPrefix(value, " ") {
			value = value[1:]
		}
		switch field {
		case "event":
			ev.Name = value
		case "data":
			data = append(data, value)
			haveData = true
		case "id":
			ev.ID = value
		}
	}
	r.done = true
	if err := r.sc.Err(); err != nil {
		return Event{}, err
	}
	if haveData {
		ev.Data = strings.Join(data, "\n")
		return ev, nil
	}
	return Event{}, io.EOF
}
