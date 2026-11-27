package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicCIDRsLeaderCancellationDoesNotFailFollower(t *testing.T) {
	var requests atomic.Int32

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		enterOnce.Do(func() { close(entered) })
		<-release
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	leaderCtx, cancelLeader := context.WithCancel(context.Background())

	leaderDone := make(chan error, 1)
	go func() {
		_, err := runtime.publicCIDRs(leaderCtx, ipFamilyIPv4)
		leaderDone <- err
	}()

	<-entered
	cancelLeader()

	select {
	case err := <-leaderDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("leader error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("leader did not return after cancellation")
	}

	followerDone := make(chan error, 1)
	go func() {
		_, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
		followerDone <- err
	}()

	// Let the follower join the in-flight request before it completes.
	time.Sleep(20 * time.Millisecond)
	close(release)

	select {
	case err := <-followerDone:
		if err != nil {
			t.Fatalf("follower failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("follower did not complete")
	}

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}

	if _, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4); err != nil {
		t.Fatalf("cached read: %v", err)
	}

	if requests.Load() != 1 {
		t.Fatalf("requests after cached read = %d, want 1", requests.Load())
	}
}

func TestPublicCIDRsFollowerCancellationDoesNotBlock(t *testing.T) {
	var requests atomic.Int32

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		enterOnce.Do(func() { close(entered) })
		<-release
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	leaderDone := make(chan error, 1)
	go func() {
		_, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
		leaderDone <- err
	}()

	<-entered

	followerCtx, cancelFollower := context.WithCancel(context.Background())
	followerDone := make(chan error, 1)
	go func() {
		_, err := runtime.publicCIDRs(followerCtx, ipFamilyIPv4)
		followerDone <- err
	}()

	time.Sleep(20 * time.Millisecond)
	cancelFollower()

	select {
	case err := <-followerDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("follower error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled follower stayed blocked on the shared request")
	}

	close(release)

	select {
	case err := <-leaderDone:
		if err != nil {
			t.Fatalf("leader failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not complete")
	}

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestPublicCIDRsAlreadyCancelledCallerSkipsRequest(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := runtime.publicCIDRs(ctx, ipFamilyIPv4)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}

	if requests.Load() != 0 {
		t.Fatalf("already cancelled caller triggered %d requests, want 0", requests.Load())
	}
}
