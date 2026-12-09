package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// subscribingHandler is testHandler plus the optional SubscriptionHandler
// half. Every accepted sink is published on sinks so a test can drive the
// publisher side; onSubscribe, when set, runs inside Subscribe (the replay
// point) before the ack is returned.
type subscribingHandler struct {
	*testHandler
	sinks       chan *StreamSink
	onSubscribe func(*StreamSink)
}

func newSubscribingHandler() *subscribingHandler {
	return &subscribingHandler{testHandler: newTestHandler(), sinks: make(chan *StreamSink, maxSubscribers+4)}
}

func (h *subscribingHandler) Subscribe(_ protocol.Request, sink *StreamSink) protocol.Response {
	if h.onSubscribe != nil {
		h.onSubscribe(sink)
	}
	h.sinks <- sink
	return protocol.Response{OK: true, Subscription: &protocol.SubscriptionAck{
		Protocol:          protocol.CompanionProtocolVersion,
		ServerProtocolMax: protocol.CompanionProtocolVersion,
	}}
}

func (h *subscribingHandler) nextSink(t *testing.T) *StreamSink {
	t.Helper()
	select {
	case sink := <-h.sinks:
		return sink
	case <-time.After(2 * time.Second):
		t.Fatal("handler was never asked to subscribe")
		return nil
	}
}

// startSubscriptionServer serves handler on a fresh socket. It records the
// goroutine baseline before the server exists and, at cleanup, closes the
// server and asserts every transport goroutine is gone again.
func startSubscriptionServer(t *testing.T, handler RequestHandler) (*Server, string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "amx-sub-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	baseline := runtime.NumGoroutine()
	socketPath := filepath.Join(dir, "d.sock")
	server, err := NewServer(socketPath, handler)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	serveDone := make(chan struct{})
	go func() {
		_ = server.Serve(context.Background())
		close(serveDone)
	}()
	t.Cleanup(func() {
		server.Close()
		<-serveDone
		_ = os.RemoveAll(dir)
		assertNoGoroutineLeak(t, baseline)
	})
	return server, socketPath
}

func assertNoGoroutineLeak(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var final int
	for time.Now().Before(deadline) {
		runtime.GC()
		final = runtime.NumGoroutine()
		if final <= baseline {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	buf := make([]byte, 1<<16)
	n := runtime.Stack(buf, true)
	t.Fatalf("goroutines leaked: baseline=%d final=%d\n%s", baseline, final, buf[:n])
}

type subscriberClient struct {
	conn    net.Conn
	scanner *bufio.Scanner
}

func dialSubscriber(t *testing.T, socketPath string) *subscriberClient {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	line, _ := json.Marshal(protocol.Request{Type: protocol.TypeSubscribe, Subscribe: &protocol.SubscribeRequest{Protocol: protocol.CompanionProtocolVersion}})
	if _, err := conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*protocol.CompanionFrameMaxBytes)
	return &subscriberClient{conn: conn, scanner: scanner}
}

func (c *subscriberClient) readLine(t *testing.T) []byte {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if !c.scanner.Scan() {
		t.Fatalf("stream ended early: %v", c.scanner.Err())
	}
	return c.scanner.Bytes()
}

func (c *subscriberClient) readAck(t *testing.T) protocol.Response {
	t.Helper()
	var resp protocol.Response
	if err := json.Unmarshal(c.readLine(t), &resp); err != nil {
		t.Fatalf("decode ack: %v", err)
	}
	return resp
}

func (c *subscriberClient) readFrame(t *testing.T) protocol.StreamFrame {
	t.Helper()
	var frame protocol.StreamFrame
	if err := json.Unmarshal(c.readLine(t), &frame); err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	return frame
}

// expectEOF reads until the server closes the stream.
func (c *subscriberClient) expectEOF(t *testing.T) {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for c.scanner.Scan() {
	}
	if err := c.scanner.Err(); err != nil {
		t.Fatalf("stream did not end with EOF: %v", err)
	}
}

func byeReason(t *testing.T, frame protocol.StreamFrame) string {
	t.Helper()
	if frame.Type != protocol.FrameBye {
		t.Fatalf("frame type = %q; want bye", frame.Type)
	}
	var bye protocol.Bye
	if err := json.Unmarshal(frame.Data, &bye); err != nil {
		t.Fatalf("decode bye: %v", err)
	}
	return bye.Reason
}

func waitDone(t *testing.T, sink *StreamSink) {
	t.Helper()
	select {
	case <-sink.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("subscription did not end")
	}
}

func TestSubscribe_ReplaysSnapshotOnConnect(t *testing.T) {
	handler := newSubscribingHandler()
	handler.onSubscribe = func(sink *StreamSink) { sink.SetSnapshot(json.RawMessage(`{"v":1,"seed":true}`)) }
	_, socketPath := startSubscriptionServer(t, handler)

	client := dialSubscriber(t, socketPath)
	ack := client.readAck(t)
	if !ack.OK || ack.Subscription == nil {
		t.Fatalf("ack = %+v; want an OK subscription", ack)
	}
	sink := handler.nextSink(t)
	if ack.Subscription.SubscriberID != sink.ID() || sink.ID() == "" {
		t.Fatalf("ack subscriber_id = %q; want the sink's %q", ack.Subscription.SubscriberID, sink.ID())
	}
	frame := client.readFrame(t)
	if frame.Type != protocol.FrameSnapshot || frame.Seq != 1 || frame.V != protocol.CompanionProtocolVersion {
		t.Fatalf("first frame = %+v; want snapshot seq 1", frame)
	}
	if string(frame.Data) != `{"v":1,"seed":true}` {
		t.Fatalf("snapshot data = %s", frame.Data)
	}

	// Frames after the replay arrive in order with advancing sequence.
	if !sink.Send(protocol.FrameHeartbeat, nil) {
		t.Fatal("Send refused on a live subscription")
	}
	if frame := client.readFrame(t); frame.Type != protocol.FrameHeartbeat || frame.Seq != 2 {
		t.Fatalf("second frame = %+v; want heartbeat seq 2", frame)
	}
}
