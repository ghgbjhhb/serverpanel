package master

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicIPLookupCachesValidIPv4(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprintln(w, "8.8.8.8")
	}))
	defer server.Close()
	lookup := &publicIPLookup{client: server.Client(), url: server.URL}
	for i := 0; i < 2; i++ {
		if got := lookup.lookup(context.Background()); got != "8.8.8.8" {
			t.Fatalf("got %q", got)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one HTTP request, got %d", got)
	}
}

func TestPublicIPLookupRejectsPrivateAndUsesFallback(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "10.0.0.1")
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "1.1.1.1")
	}))
	defer fallback.Close()
	lookup := &publicIPLookup{client: &http.Client{Timeout: time.Second}, url: primary.URL, fallback: fallback.URL}
	if got := lookup.lookup(context.Background()); got != "1.1.1.1" {
		t.Fatalf("fallback got %q", got)
	}
}

func TestPublicIPsExcludePrivateAndDeduplicate(t *testing.T) {
	got := publicIPs([]string{"10.0.41.8", "172.17.0.1", "100.64.1.2", "8.8.8.8", "8.8.8.8", "2606:4700:4700::1111"}, "1.1.1.1")
	want := []string{"1.1.1.1", "2606:4700:4700::1111", "8.8.8.8"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPublicIPLookupDoesNotCacheCancelledRequest(t *testing.T) {
	lookup := &publicIPLookup{client: http.DefaultClient, url: "http://127.0.0.1/"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := lookup.lookup(ctx); got != "" || !lookup.expires.IsZero() {
		t.Fatalf("cancelled request cached: ip=%q expiration=%v", got, lookup.expires)
	}
}
