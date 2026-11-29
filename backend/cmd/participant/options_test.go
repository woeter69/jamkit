package main

import (
	"testing"
	"time"
)

func TestDemoDurationOptions(t *testing.T) {
	base := options{cert: "ca", tokenFile: "token", user: "alice", create: "Room", track: "tone", waitParticipants: 1, timeout: time.Second}
	for _, duration := range []time.Duration{-time.Second, time.Microsecond, 25 * time.Hour} {
		o := base
		o.trackDuration = duration
		if err := validate(o); err == nil {
			t.Fatalf("invalid duration accepted: %s", duration)
		}
	}
	o := base
	o.autoAdvance = true
	if err := validate(o); err == nil {
		t.Fatal("auto advance without known duration accepted")
	}
	o.trackDuration = time.Second
	if err := validate(o); err == nil {
		t.Fatal("auto advance without ongoing connection accepted")
	}
	o.stayConnected = true
	if err := validate(o); err != nil {
		t.Fatal(err)
	}
	o.track = ""
	if err := validate(o); err == nil {
		t.Fatal("duration without a selected track accepted")
	}
	if err := validate(base); err != nil {
		t.Fatalf("unknown duration compatibility: %v", err)
	}
}
