// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The TTL literals are not the constants. Moving remoteFitTTL,
// remoteFitFailedTTL, or the freshness comparison fails a named row.
// Now left nil still records a measurement with the wall clock.
func TestRemoteFitFreshness(t *testing.T) {
	t.Run("remoteFitTTL", func(t *testing.T) {
		if remoteFitTTL != time.Hour {
			t.Fatalf("remoteFitTTL = %s, want 1h", remoteFitTTL)
		}
	})
	t.Run("remoteFitFailedTTL", func(t *testing.T) {
		if remoteFitFailedTTL != 10*time.Minute {
			t.Fatalf("remoteFitFailedTTL = %s, want 10m", remoteFitFailedTTL)
		}
	})

	var okFetches, failFetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.svg":
			okFetches.Add(1)
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(fitSampleSVG))
		default:
			failFetches.Add(1)
			http.Error(w, "no", http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	okURL := srv.URL + "/ok.svg"
	failURL := srv.URL + "/nope"

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rows := []struct {
		name      string
		src       string
		fetches   *atomic.Int32
		age       time.Duration
		wantKnown bool
		wantOK    bool
	}{
		{"success-just-under-1h", okURL, &okFetches, time.Hour - time.Nanosecond, true, true},
		{"success-at-1h", okURL, &okFetches, time.Hour, false, true},
		{"failure-just-under-10m", failURL, &failFetches, 10*time.Minute - time.Nanosecond, true, false},
		{"failure-at-10m", failURL, &failFetches, 10 * time.Minute, false, false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			now := base
			s := &Server{Now: func() time.Time { return now }}
			before := row.fetches.Load()
			first, ok := s.measureRemote(context.Background(), row.src)
			if ok != row.wantOK {
				t.Fatalf("measure ok %v, want %v", ok, row.wantOK)
			}
			if row.fetches.Load() != before+1 {
				t.Fatalf("fetches %d, want %d", row.fetches.Load(), before+1)
			}
			now = base.Add(row.age)
			fit, knownOK, known := s.knownRemoteFit(row.src)
			if known != row.wantKnown {
				t.Fatalf("known %v, want %v", known, row.wantKnown)
			}
			if known && (knownOK != row.wantOK || fit != first) {
				t.Fatalf("known fit %+v ok %v, want %+v ok %v", fit, knownOK, first, row.wantOK)
			}
			before = row.fetches.Load()
			again, ok := s.measureRemote(context.Background(), row.src)
			if ok != row.wantOK {
				t.Fatalf("remeasure ok %v, want %v", ok, row.wantOK)
			}
			delta := row.fetches.Load() - before
			if row.wantKnown && delta != 0 {
				t.Fatalf("refetched a fresh measurement (%d)", delta)
			}
			if !row.wantKnown && delta != 1 {
				t.Fatalf("fetches after expiry %d, want 1", delta)
			}
			if row.wantKnown && again != first {
				t.Fatalf("remeasure %+v, want %+v", again, first)
			}
		})
	}

	t.Run("nil-Now-measurement-taken-today", func(t *testing.T) {
		s := &Server{}
		before := okFetches.Load()
		first, ok := s.measureRemote(context.Background(), okURL)
		if !ok || first.Width != 300 {
			t.Fatalf("measure %+v ok %v, want the sample SVG", first, ok)
		}
		if okFetches.Load() != before+1 {
			t.Fatalf("fetches %d, want %d", okFetches.Load(), before+1)
		}
		fit, knownOK, known := s.knownRemoteFit(okURL)
		if !known || !knownOK || fit != first {
			t.Fatalf("known %+v ok %v known %v, want the measurement just taken", fit, knownOK, known)
		}
		before = okFetches.Load()
		again, ok := s.measureRemote(context.Background(), okURL)
		if !ok || again != first || okFetches.Load() != before {
			t.Fatalf("remeasure %+v ok %v fetches %d, want the same measurement", again, ok, okFetches.Load()-before)
		}
	})
}
