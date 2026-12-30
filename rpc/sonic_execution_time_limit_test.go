package rpc

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

type contextRecorder struct {
	ctx chan context.Context
}

func (r *contextRecorder) Record(ctx context.Context) {
	r.ctx <- ctx
}

type writeBlocker struct {
	ServerCodec
	writing chan struct{}
	release chan struct{}
}

func (b *writeBlocker) writeJSON(ctx context.Context, msg *jsonrpcMessage, isError bool) error {
	b.writing <- struct{}{}
	<-b.release
	return b.ServerCodec.writeJSON(ctx, msg, isError)
}

func TestExecutionTimeLimit_MethodContextStaysLiveUntilResponseIsWritten(t *testing.T) {
	t.Parallel()

	recorder := &contextRecorder{ctx: make(chan context.Context, 1)}
	server := NewServer()
	if err := server.RegisterName("recorder", recorder); err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()
	codec := &writeBlocker{
		ServerCodec: NewCodec(serverConn),
		writing:     make(chan struct{}),
		release:     make(chan struct{}),
	}
	go server.ServeCodec(codec, 0)
	go io.Copy(io.Discard, clientConn)

	if _, err := io.WriteString(clientConn, `{"jsonrpc":"2.0","id":1,"method":"recorder_record"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	ctx := <-recorder.ctx
	<-codec.writing
	if err := ctx.Err(); err != nil {
		t.Fatalf("method context ended before the response was written: %v", err)
	}

	close(codec.release)
	select {
	case <-ctx.Done():
		if err := ctx.Err(); err != context.Canceled {
			t.Fatalf("method context ended with %v, want %v", err, context.Canceled)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("method context still live after the response was written")
	}
}
