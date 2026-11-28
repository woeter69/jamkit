package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"time"

	"appljamkit/backend/internal/simulation"
)

func main() {
	network := flag.Bool("network", false, "run a TLS loopback gRPC demo with three virtual clocks")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if *network {
		result, err := simulation.RunNetworkDemo(ctx)
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			log.Fatal(err)
		}
		return
	}
	result, err := simulation.RunThreeParticipantDemo(ctx)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}
