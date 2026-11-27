package oracle

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

// Event is one server-sent event.
type Event struct {
	Name string
	Data string
}

var errStopStream = errors.New("stop stream")

const maxSSELine = 1 << 20

// ReadSSE parses a text/event-stream body and calls fn for every event. It
// follows the WHATWG rules: lines end in LF, CR or CRLF, a blank line
// dispatches the event, comment lines start with a colon, and several data
// lines join with a newline. Returning an error from fn stops the read.
func ReadSSE(r io.Reader, fn func(Event) error) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var name string
	var data []string
	dispatch := func() error {
		if len(data) == 0 && name == "" {
			return nil
		}
		ev := Event{Name: name, Data: strings.Join(data, "\n")}
		name, data = "", nil
		return fn(ev)
	}
	for {
		line, err := readLine(br)
		if err != nil && line == "" && !errors.Is(err, errLineEnd) {
			if errors.Is(err, io.EOF) {
				return dispatch()
			}
			return err
		}
		if line == "" {
			if derr := dispatch(); derr != nil {
				if errors.Is(derr, errStopStream) {
					return nil
				}
				return derr
			}
		} else if line[0] != ':' {
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				name = value
			case "data":
				data = append(data, value)
			}
		}
		if err != nil && !errors.Is(err, errLineEnd) {
			if errors.Is(err, io.EOF) {
				return dispatch()
			}
			return err
		}
	}
}

var errLineEnd = errors.New("line end")

// readLine returns the next line without its terminator. It returns
// errLineEnd together with a complete line, io.EOF at end of input.
func readLine(br *bufio.Reader) (string, error) {
	var sb strings.Builder
	for {
		b, err := br.ReadByte()
		if err != nil {
			return sb.String(), err
		}
		switch b {
		case '\n':
			return sb.String(), nil
		case '\r':
			if next, perr := br.Peek(1); perr == nil && next[0] == '\n' {
				_, _ = br.ReadByte()
			}
			return sb.String(), nil
		}
		if sb.Len() >= maxSSELine {
			return "", errors.New("oracle: event stream line too long")
		}
		sb.WriteByte(b)
	}
}
