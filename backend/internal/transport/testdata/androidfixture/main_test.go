package main

import (
	"testing"
	"time"
)

func TestFixtureOptions(t *testing.T) {
	for _, version := range []string{"1.2", "1.3"} {
		if err := (fixtureOptions{certificateHost: "localhost", tlsVersion: version}).validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range []fixtureOptions{{certificateHost: "localhost", tlsVersion: "1.1"}, {tlsVersion: "1.3"}, {certificateHost: "localhost", tlsVersion: "1.3", identityDelay: -time.Second}, {certificateHost: "localhost", tlsVersion: "1.3", identityDelay: 2 * time.Second}, {certificateHost: "localhost", tlsVersion: "1.3", identityBytes: 100*1024 + 1}} {
		if o.validate() == nil {
			t.Fatal("invalid options accepted")
		}
	}
}
