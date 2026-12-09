package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

func TestSubscribe_OverflowDisconnects(t *testing.T) {
	prev := streamWriteDeadline
	streamWriteDeadline = 200 * time.Millisecond
	t.Cleanup(func() { streamWriteDeadline = prev })

	handler := newSubscribingHandler()
	server, socketPath := startSubscriptionServer(t, handler)
	client := dialSubscriber(t, socketPath)
	if ack := client.readAck(t); !ack.OK {
		t.Fatalf("ack = %+v", ack)
	}
	sink := handler.nextSink(t)

	// The client reads nothing. Large frames fill the socket buffer, park the
	// writer, and then the queue; the stream must end rather than block Send.
	payload := json.RawMessage(`"` + strings.Repeat("x", 64*1024) + `"`)
	for i := 0; i < 4*streamQueueSize && sink.Send(protocol.FrameNotification, payload); i++ {
	}
	waitDone(t, sink)
	if got := server.Metrics().SubscribersSlowConsumer; got != 1 {
		t.Fatalf("slow consumer count = %d; want 1", got)
	}
	client.expectEOF(t)
	deadline := time.Now().Add(2 * time.Second)
	for server.Metrics().SubscribersActive != 0 {
		if time.Now().After(deadline) {
			t.Fatal("slow subscriber was never unregistered")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSubscribe_SubscriberLimit(t *testing.T) {
	handler := newSubscribingHandler()
	server, socketPath := startSubscriptionServer(t, handler)
	for i := 0; i < maxSubscribers; i++ {
		client := dialSubscriber(t, socketPath)
		if ack := client.readAck(t); !ack.OK {
			t.Fatalf("subscriber %d refused: %+v", i, ack)
		}
	}
	extra := dialSubscriber(t, socketPath)
	resp := extra.readAck(t)
	if resp.OK || resp.Error != "subscriber_limit" {
		t.Fatalf("subscriber %d response = %+v; want subscriber_limit", maxSubscribers+1, resp)
	}
	extra.expectEOF(t)
	metrics := server.Metrics()
	if metrics.SubscribersActive != maxSubscribers || metrics.SubscribersRejected != 1 {
		t.Fatalf("metrics active=%d rejected=%d; want %d and 1", metrics.SubscribersActive, metrics.SubscribersRejected, maxSubscribers)
	}
	info, err := os.Stat(socketPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket mode = %o; want 600", perm)
	}
}

func TestSubscribe_CloseEndsLiveSubscribersPromptly(t *testing.T) {
	handler := newSubscribingHandler()
	server, socketPath := startSubscriptionServer(t, handler)
	var clients []*subscriberClient
	for i := 0; i < 3; i++ {
		client := dialSubscriber(t, socketPath)
		if ack := client.readAck(t); !ack.OK {
			t.Fatalf("ack = %+v", ack)
		}
		clients = append(clients, client)
	}

	closed := make(chan struct{})
	go func() {
		server.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close blocked on live subscribers")
	}
	for _, client := range clients {
		if reason := byeReason(t, client.readFrame(t)); reason != protocol.ByeShutdown {
			t.Fatalf("bye reason = %q; want %q", reason, protocol.ByeShutdown)
		}
		client.expectEOF(t)
	}
	if got := server.Metrics().SubscribersActive; got != 0 {
		t.Fatalf("active subscribers after Close = %d; want 0", got)
	}
}

func TestSubscribe_ServeCancellationEndsSubscribers(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "amx-subcancel-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	handler := newSubscribingHandler()
	socketPath := filepath.Join(dir, "d.sock")
	server, err := NewServer(socketPath, handler)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	serveDone := make(chan struct{})
	go func() {
		_ = server.Serve(ctx)
		close(serveDone)
	}()
	client := dialSubscriber(t, socketPath)
	if ack := client.readAck(t); !ack.OK {
		t.Fatalf("ack = %+v", ack)
	}
	cancel()
	select {
	case <-serveDone:
	case <-time.After(time.Second):
		t.Fatal("Serve did not drain a live subscriber after cancellation")
	}
	if reason := byeReason(t, client.readFrame(t)); reason != protocol.ByeShutdown {
		t.Fatalf("bye reason = %q; want %q", reason, protocol.ByeShutdown)
	}
}

func TestSubscribe_PeerCloseEndsSubscription(t *testing.T) {
	handler := newSubscribingHandler()
	server, socketPath := startSubscriptionServer(t, handler)
	client := dialSubscriber(t, socketPath)
	if ack := client.readAck(t); !ack.OK {
		t.Fatalf("ack = %+v", ack)
	}
	sink := handler.nextSink(t)
	_ = client.conn.Close()
	waitDone(t, sink)
	deadline := time.Now().Add(2 * time.Second)
	for server.Metrics().SubscribersActive != 0 {
		if time.Now().After(deadline) {
			t.Fatal("closed subscriber was never unregistered")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSubscribe_OneShotRequestsUnaffected(t *testing.T) {
	handler := newSubscribingHandler()
	_, socketPath := startSubscriptionServer(t, handler)
	client := dialSubscriber(t, socketPath)
	if ack := client.readAck(t); !ack.OK {
		t.Fatalf("ack = %+v", ack)
	}
	sink := handler.nextSink(t)

	// A line written on the stream is not a second request.
	line, _ := json.Marshal(protocol.Request{Type: protocol.TypeHealth})
	if _, err := client.conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write on stream: %v", err)
	}

	// A one-shot request on its own connection still gets exactly one answer
	// while the subscription is live.
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	data, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var resp protocol.Response
	if err := json.Unmarshal(bytes.TrimSpace(data), &resp); err != nil || !resp.OK {
		t.Fatalf("one-shot response = %q (%v)", data, err)
	}

	sink.Send(protocol.FrameHeartbeat, nil)
	if frame := client.readFrame(t); frame.Type != protocol.FrameHeartbeat {
		t.Fatalf("frame = %+v; want heartbeat", frame)
	}
	handler.mu.Lock()
	handled := len(handler.requests)
	handler.mu.Unlock()
	if handled != 1 {
		t.Fatalf("Handle called %d times; want 1 (the stream line must be ignored)", handled)
	}
}

func TestSubscribe_HandlerWithoutSubscriptionIsUnknownType(t *testing.T) {
	handler := newTestHandler()
	_, socketPath := startSubscriptionServer(t, handler)
	client := dialSubscriber(t, socketPath)
	resp := client.readAck(t)
	if resp.OK || resp.Error != "unknown request type: subscribe" {
		t.Fatalf("response = %+v; want unknown request type", resp)
	}
	client.expectEOF(t)
	if len(handler.requests) != 0 {
		t.Fatal("subscribe reached Handle")
	}
}

func TestSubscribe_OversizeFrameIsDroppedAndCounted(t *testing.T) {
	handler := newSubscribingHandler()
	big := json.RawMessage(`"` + strings.Repeat("x", protocol.CompanionFrameMaxBytes) + `"`)
	handler.onSubscribe = func(sink *StreamSink) { sink.SetSnapshot(big) }
	server, socketPath := startSubscriptionServer(t, handler)
	client := dialSubscriber(t, socketPath)
	if ack := client.readAck(t); !ack.OK {
		t.Fatalf("ack = %+v", ack)
	}
	sink := handler.nextSink(t)
	// The stream keeps only the newest pending snapshot. Wait until the writer
	// has inspected the oversized one before replacing it with the small one.
	deadline := time.Now().Add(5 * time.Second)
	for server.Metrics().StreamFramesOversize == 0 {
		if time.Now().After(deadline) {
			t.Fatal("oversized snapshot was not inspected by the stream writer")
		}
		time.Sleep(5 * time.Millisecond)
	}
	sink.SetSnapshot(json.RawMessage(`"small"`))
	frame := client.readFrame(t)
	if frame.Type != protocol.FrameSnapshot || string(frame.Data) != `"small"` || frame.Seq != 1 {
		t.Fatalf("frame = %+v; want the small snapshot as seq 1", frame)
	}
	// A client can read the bytes before the writer returns from Write and
	// increments its counter. EOF follows completion of the writer loop.
	sink.end("")
	client.expectEOF(t)
	if got := server.Metrics().StreamFramesOversize; got != 1 {
		t.Fatalf("oversize count = %d; want 1", got)
	}
	if got := server.Metrics().StreamFramesWritten; got != 1 {
		t.Fatalf("frames written = %d; want 1", got)
	}
}
