package hubwire_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

type emptyIndex struct{}

func (emptyIndex) Put(context.Context, contracthub.SessionEntry) error { return nil }
func (emptyIndex) Get(context.Context, string) (contracthub.SessionEntry, error) {
	return contracthub.SessionEntry{}, apphub.ErrSessionNotFound
}
func (emptyIndex) Remove(context.Context, string) error { return nil }
func (emptyIndex) List(context.Context) ([]contracthub.SessionEntry, error) {
	return nil, nil
}

func TestRealTransportHandshake(t *testing.T) {
	path := testPipePath()
	listener, err := hubsrv.Listen(path)
	if err != nil {
		t.Fatalf("Listen(%q): %v", path, err)
	}
	hubID := contracthub.HubUPID{
		InstallID:    "hubwire-install",
		PID:          os.Getpid(),
		StartedAt:    time.Now().UTC(),
		BootID:       "hubwire-boot",
		ProtoVersion: contracthub.ProtoVersion,
	}
	srv, err := hubsrv.New(hubsrv.Options{
		Hub:                hubID,
		Index:              emptyIndex{},
		Listener:           listener,
		SessionResidency:   sessionunit.New(sessionunit.Options{Index: emptyIndex{}}),
		BoardPresence:      &boardunit.Presence{},
		SubagentProjection: subagentunit.Projection{},
	})
	if err != nil {
		_ = listener.Close()
		t.Fatalf("New: %v", err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := hubwire.Dial(ctx, path, 5*time.Second)
	if err != nil {
		_ = srv.Close()
		t.Fatalf("hubwire.Dial: %v", err)
	}
	readSide, writeSide, extra, err := hubwire.SplitDuplex(conn)
	if err != nil {
		_ = conn.Close()
		_ = srv.Close()
		t.Fatalf("hubwire.SplitDuplex: %v", err)
	}
	if extra != nil {
		defer extra.Close()
	}
	reader := contracthub.NewFrameReader(readSide)
	writer := contracthub.NewFrameWriter(writeSide)
	frame, err := contracthub.NewRequestFrame("hello-1", contracthub.MethodHello,
		map[string]any{"install_id": hubID.InstallID, "driver_id": "hubwire-test", "kind": "test"})
	if err != nil {
		t.Fatalf("encode hello: %v", err)
	}
	if err := writer.WriteFrame(frame); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	reply, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("read hello reply: %v", err)
	}
	if reply.Error != nil {
		t.Fatalf("hello reply error: %+v", reply.Error)
	}
	var welcome struct {
		ProtoVersion int                 `json:"proto_version"`
		Hub          contracthub.HubUPID `json:"hub"`
	}
	if err := reply.DecodeResult(&welcome); err != nil {
		t.Fatalf("decode hello reply: %v", err)
	}
	if welcome.ProtoVersion != contracthub.ProtoVersion || !welcome.Hub.Equal(hubID) {
		t.Fatalf("welcome = %+v, want proto=%d hub=%+v", welcome, contracthub.ProtoVersion, hubID)
	}
	if extra != nil {
		_ = extra.Close()
	}
	handle := hubwire.PipeHandleOf(conn)
	hubwire.CloseConnection(conn, handle, t.Logf)
	closeDone := make(chan struct{})
	go func() {
		_ = srv.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("hub server did not close after client transport closed")
	}
	select {
	case err := <-serveDone:
		if err != nil && err != io.EOF {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
}

func testPipePath() string {
	if os.PathSeparator == '\\' {
		return fmt.Sprintf(`\\.\pipe\seelex-hubwire-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return fmt.Sprintf("/tmp/seelex-hubwire-test-%d-%d.sock", os.Getpid(), time.Now().UnixNano())
}
