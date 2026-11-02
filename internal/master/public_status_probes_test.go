package master

import (
	"testing"
	"time"
)

func TestLatestProbesUsesNewestCurrentCarrierSample(t *testing.T) {
	a := testApp(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, sid := range []string{"alpha", "beta"} {
		if err := a.DB.Create(&Server{ID: sid, Name: sid}).Error; err != nil {
			t.Fatal(err)
		}
	}
	samples := []NetworkProbeSample{
		{ServerID: "alpha", Carrier: "telecom", SampledAt: now.Add(-10 * time.Minute), LatencyMS: 120, Sent: 5, Received: 1},
		{ServerID: "alpha", Carrier: "telecom", SampledAt: now.Add(-time.Minute), LatencyMS: 28.56, Sent: 5, Received: 4},
		{ServerID: "alpha", Carrier: "mobile", SampledAt: now.Add(-16 * time.Minute), LatencyMS: 999, Sent: 5, Received: 5},
		{ServerID: "alpha", Carrier: "unicom", SampledAt: now.Add(-time.Minute), LatencyMS: 39.96, Sent: 0, Received: 0},
		{ServerID: "beta", Carrier: "mobile", SampledAt: now.Add(-2 * time.Minute), LatencyMS: 10.13, Sent: 5, Received: 5},
		// History of removed servers must never leak into current results.
		{ServerID: "deleted", Carrier: "mobile", SampledAt: now, LatencyMS: 1, Sent: 3, Received: 3},
	}
	for _, sample := range samples {
		if err := a.DB.Create(&sample).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := a.getLatestProbesSince(now.Add(-15 * time.Minute))
	if len(got) != 2 {
		t.Fatalf("expected 2 active servers, got %v", got)
	}
	if len(got["alpha"]) != 2 || got["alpha"]["telecom"].LatencyMS != 28.6 ||
		got["alpha"]["telecom"].LossPercent != 20 ||
		got["alpha"]["unicom"].LatencyMS != 40 ||
		got["alpha"]["unicom"].LossPercent != 0 {
		t.Fatalf("incorrect alpha samples: %#v", got["alpha"])
	}
	if len(got["beta"]) != 1 || got["beta"]["mobile"].LatencyMS != 10.1 {
		t.Fatalf("incorrect beta samples: %#v", got["beta"])
	}
}
