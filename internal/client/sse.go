package client

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
)

type SSEStream struct {
	resp   *http.Response
	reader *bufio.Reader
}

func NewSSEStream(resp *http.Response) *SSEStream {
	return &SSEStream{resp: resp, reader: bufio.NewReaderSize(resp.Body, 64*1024)}
}

func (s *SSEStream) Close() error { return s.resp.Body.Close() }

// ReadLoop consumes SSE frames until EOF/cancellation. onEvent receives the raw
// JSON payload from the data field; frame type is additionally provided for
// callers that need to distinguish heartbeat from domain events.
func (s *SSEStream) ReadLoop(ctx context.Context, onEvent func(eventType string, data []byte)) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.resp.Body.Close()
		case <-done:
		}
	}()

	var eventType string
	var dataLines []string
	dispatch := func() {
		if len(dataLines) > 0 {
			if eventType == "" {
				eventType = "message"
			}
			onEvent(eventType, []byte(strings.Join(dataLines, "\n")))
		}
		eventType = ""
		dataLines = nil
	}

	for {
		line, err := s.reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || strings.Contains(err.Error(), "use of closed") {
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			eventType = value
		case "data":
			dataLines = append(dataLines, value)
		}
	}
}
