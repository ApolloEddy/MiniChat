package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestManagedHTTPServerDynamicPortAndCollision(t *testing.T) {
	first := NewManagedHTTPServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Stop(context.Background()) })
	if first.Address() == "127.0.0.1:0" {
		t.Fatal("dynamic control port was not resolved")
	}

	second := NewManagedHTTPServer(first.Address(), http.NotFoundHandler())
	if err := second.Start(); err == nil {
		_ = second.Stop(context.Background())
		t.Fatal("second server unexpectedly bound an occupied port")
	}
	if second.LastError() == "" {
		t.Fatal("port collision did not retain a diagnostic")
	}
}

func TestManagedHTTPServerStopCancelsLongLivedRequest(t *testing.T) {
	started := make(chan struct{})
	server := NewManagedHTTPServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if flusher, ok := w.(http.Flusher); ok {
			_, _ = io.WriteString(w, "ready\n")
			flusher.Flush()
		}
		close(started)
		<-r.Context().Done()
	}))
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	requestDone := make(chan struct{})
	go func() {
		response, err := http.Get("http://" + server.Address())
		if err == nil {
			_, _ = io.ReadAll(response.Body)
			_ = response.Body.Close()
		}
		close(requestDone)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("long-lived request did not start")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := server.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shutdown waited too long for a long-lived request: %v", elapsed)
	}
	select {
	case <-requestDone:
	case <-time.After(time.Second):
		t.Fatal("client request remained open after shutdown")
	}
}

func TestAdminRejectsCrossOriginMutation(t *testing.T) {
	team := NewManagedHTTPServer("127.0.0.1:0", http.NotFoundHandler())
	controller := NewAdminController(nil, team, "http://10.66.0.1:8080", func() {})
	server := NewManagedHTTPServer("127.0.0.1:0", controller.Handler())
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	request, err := http.NewRequest(http.MethodPost, "http://"+server.Address()+"/api/admin/shutdown", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://example.invalid")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("unexpected status: %d", response.StatusCode)
	}
}
