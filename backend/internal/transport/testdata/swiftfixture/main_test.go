package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestFixtureRoundTrips(t *testing.T) {
	for kind, original := range fixtures() {
		if kind == "boundary" {
			continue
		}
		data, err := proto.Marshal(original)
		if err != nil {
			t.Fatal(err)
		}
		input, err := json.Marshal(request{Operation: "roundtrip", Kind: kind, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := run(bytes.NewReader(input), &output); err != nil {
			t.Fatal(err)
		}
		var result map[string][]byte
		if err := json.Unmarshal(output.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		decoded := original.ProtoReflect().New().Interface()
		if err := proto.Unmarshal(result["data"], decoded); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(original, decoded) {
			t.Fatalf("%s changed", kind)
		}
	}
}

func TestFixtureRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", `{"operation":"unknown"}`, `{"operation":"roundtrip","kind":"unknown"}`, `{"operation":"roundtrip","kind":"server","data":"Yv8="}`, strings.Repeat(" ", 1024*1024+1)} {
		if err := run(strings.NewReader(input), &bytes.Buffer{}); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
}
