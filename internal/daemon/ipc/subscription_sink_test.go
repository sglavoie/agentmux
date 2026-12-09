package ipc

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// gatedConn is a streamConn whose Write blocks until released, so a test can
// hold the writer mid-frame while it fills the snapshot slot or the queue.
type gatedConn struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	writing chan struct{} // receives once per Write entry
	release chan struct{} // each receive lets one Write finish
	closed  chan struct{}
	once    sync.Once
}

func newGatedConn() *gatedConn {
	return &gatedConn{writing: make(chan struct{}, 256), release: make(chan struct{}, 256), closed: make(chan struct{})}
}

func (c *gatedConn) Write(p []byte) (int, error) {
	c.writing <- struct{}{}
	select {
	case <-c.release:
	case <-c.closed:
		return 0, io.ErrClosedPipe
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func (c *gatedConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *gatedConn) SetReadDeadline(time.Time) error  { return nil }
func (c *gatedConn) SetWriteDeadline(time.Time) error { return nil }

func (c *gatedConn) frames(t *testing.T) []protocol.StreamFrame {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var frames []protocol.StreamFrame
	for _, line := range strings.Split(strings.TrimSpace(c.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var frame protocol.StreamFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		frames = append(frames, frame)
	}
	return frames
}

func (c *gatedConn) awaitWrite(t *testing.T) {
	t.Helper()
	select {
	case <-c.writing:
	case <-time.After(2 * time.Second):
		t.Fatal("writer never wrote")
	}
}

func runWriter(s *Server, sink *StreamSink, conn streamConn) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.streamFrames(sink, conn)
	}()
	return done
}

func TestStreamSink_SnapshotIsLatestWins(t *testing.T) {
	s := newTestServer()
	sink := newStreamSink("sub-test", &s.subscriptionMetrics)
	conn := newGatedConn()
	writerDone := runWriter(s, sink, conn)

	sink.SetSnapshot(json.RawMessage(`"a"`))
	conn.awaitWrite(t) // the writer holds "a" mid-write
	sink.SetSnapshot(json.RawMessage(`"b"`))
	sink.SetSnapshot(json.RawMessage(`"c"`))
	conn.release <- struct{}{}
	conn.awaitWrite(t)
	conn.release <- struct{}{}

	sink.end("")
	<-writerDone
	frames := conn.frames(t)
	if len(frames) != 2 || string(frames[0].Data) != `"a"` || string(frames[1].Data) != `"c"` {
		t.Fatalf("frames = %+v; want a then c, with b coalesced away", frames)
	}
	if frames[1].Seq != 2 {
		t.Fatalf("coalesced snapshot seq = %d; want 2", frames[1].Seq)
	}
}

func TestStreamSink_SnapshotDrainsBeforeQueue(t *testing.T) {
	s := newTestServer()
	sink := newStreamSink("sub-test", &s.subscriptionMetrics)
	conn := newGatedConn()
	writerDone := runWriter(s, sink, conn)

	sink.Send(protocol.FrameHeartbeat, nil)
	conn.awaitWrite(t)
	sink.Send(protocol.FrameNotification, json.RawMessage(`{}`))
	sink.SetSnapshot(json.RawMessage(`"snap"`))
	for i := 0; i < 3; i++ {
		conn.release <- struct{}{}
		if i < 2 {
			conn.awaitWrite(t)
		}
	}
	sink.end("")
	<-writerDone
	frames := conn.frames(t)
	var types []protocol.StreamFrameType
	for _, f := range frames {
		types = append(types, f.Type)
	}
	want := []protocol.StreamFrameType{protocol.FrameHeartbeat, protocol.FrameSnapshot, protocol.FrameNotification}
	if len(types) != len(want) {
		t.Fatalf("frame types = %v; want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("frame types = %v; want %v", types, want)
		}
	}
}

func TestStreamSink_OverflowSendsSlowConsumerBye(t *testing.T) {
	s := newTestServer()
	sink := newStreamSink("sub-test", &s.subscriptionMetrics)
	conn := newGatedConn()
	writerDone := runWriter(s, sink, conn)

	sink.Send(protocol.FrameHeartbeat, nil)
	conn.awaitWrite(t) // the writer holds frame 1; the queue is empty
	for i := 0; i < streamQueueSize; i++ {
		if !sink.Send(protocol.FrameHeartbeat, nil) {
			t.Fatalf("Send %d refused before the queue was full", i)
		}
	}
	if sink.Send(protocol.FrameHeartbeat, nil) {
		t.Fatal("Send past the queue bound was accepted")
	}
	waitDone(t, sink)
	if sink.Send(protocol.FrameHeartbeat, nil) {
		t.Fatal("Send after the end was accepted")
	}

	conn.release <- struct{}{} // finish frame 1
	conn.awaitWrite(t)         // the bye
	conn.release <- struct{}{}
	<-writerDone

	frames := conn.frames(t)
	if len(frames) != 2 {
		t.Fatalf("frames = %+v; want the in-flight frame then a bye, and no queued frame", frames)
	}
	if reason := byeReason(t, frames[1]); reason != protocol.ByeSlowConsumer {
		t.Fatalf("bye reason = %q; want %q", reason, protocol.ByeSlowConsumer)
	}
	if got := s.Metrics().SubscribersSlowConsumer; got != 1 {
		t.Fatalf("slow consumer count = %d; want 1", got)
	}
}
