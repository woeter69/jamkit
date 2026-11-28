package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestThreeSeparateProcessesSynchronize(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess integration test")
	}
	root := t.TempDir()
	build := func(name string) string {
		t.Helper()
		path := filepath.Join(root, name)
		cmd := exec.Command("go", "build", "-o", path, "../"+name)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v: %s", name, err, output)
		}
		return path
	}
	server, participant, credentials := build("server"), build("participant"), build("devcredentials")
	credsDir := filepath.Join(root, "creds")
	issue := func(user, token string, initial bool) {
		t.Helper()
		args := []string{"-user", user, "-token-out", filepath.Join(root, token)}
		if initial {
			args = append(args, "-out", credsDir)
		} else {
			args = append(args, "-signing-key", filepath.Join(credsDir, "jwt-private.pem"))
		}
		if output, err := exec.Command(credentials, args...).CombinedOutput(); err != nil {
			t.Fatalf("credentials: %v: %s", err, output)
		}
	}
	issue("alice", "alice.token", true)
	issue("bob", "bob.token", false)
	issue("carol", "carol.token", false)
	port := func() string {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := listener.Addr().String()
		_ = listener.Close()
		return addr
	}
	grpcAddr, healthAddr := port(), port()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	serverCmd := exec.CommandContext(ctx, server)
	serverCmd.Env = append(os.Environ(), "JAMKIT_GRPC_LISTEN="+grpcAddr, "JAMKIT_HEALTH_LISTEN="+healthAddr, "JAMKIT_TLS_CERT_FILE="+filepath.Join(credsDir, "tls-server.pem"), "JAMKIT_TLS_KEY_FILE="+filepath.Join(credsDir, "tls-server.key"), "JAMKIT_JWT_PUBLIC_KEY_FILE="+filepath.Join(credsDir, "jwt-public.pem"))
	var serverLog bytes.Buffer
	serverCmd.Stdout, serverCmd.Stderr = &serverLog, &serverLog
	if err := serverCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = serverCmd.Process.Kill(); _ = serverCmd.Wait() }()
	ready := false
	for i := 0; i < 100; i++ {
		response, err := http.Get("http://" + healthAddr + "/healthz")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("server did not start: %s", serverLog.String())
	}
	type peer struct {
		cmd    *exec.Cmd
		stdout *os.File
		stderr bytes.Buffer
		path   string
	}
	start := func(user string, extra ...string) *peer {
		t.Helper()
		path := filepath.Join(root, user+".jsonl")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"-addr", grpcAddr, "-ca", filepath.Join(credsDir, "tls-server.pem"), "-token-file", filepath.Join(root, user+".token"), "-user", user}
		args = append(args, extra...)
		cmd := exec.CommandContext(ctx, participant, args...)
		p := &peer{cmd: cmd, stdout: file, path: path}
		cmd.Stdout, cmd.Stderr = file, &p.stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	alice := start("alice", "-create", "demo", "-track", "tone-A", "-wait-participants", "3", "-clock-offset", "300ms", "-drift", "2s")
	defer func() { _ = alice.cmd.Process.Kill() }()
	var invite string
	for i := 0; i < 100; i++ {
		data, _ := os.ReadFile(alice.path)
		var first map[string]any
		if json.Unmarshal(bytes.SplitN(data, []byte("\n"), 2)[0], &first) == nil {
			invite, _ = first["invite_code"].(string)
		}
		if invite != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if invite == "" {
		t.Fatalf("host did not create room: %s", alice.stderr.String())
	}
	bob := start("bob", "-invite", invite, "-clock-offset=-700ms")
	carol := start("carol", "-invite", invite, "-clock-offset", "1200ms", "-prepare-delay", "100ms")
	peers := []*peer{alice, bob, carol}
	for _, p := range peers {
		if err := p.cmd.Wait(); err != nil {
			t.Fatalf("participant failed: %v: %s", err, p.stderr.String())
		}
		_ = p.stdout.Close()
	}
	var starts []int64
	type eventLine struct {
		Event        string `json:"event"`
		ServerStart  int64  `json:"server_start_unix_nanos"`
		LocalTrigger int64  `json:"local_trigger_unix_nanos"`
		Action       string `json:"action"`
	}
	offsets := []time.Duration{300 * time.Millisecond, -700 * time.Millisecond, 1200 * time.Millisecond}
	for i, p := range peers {
		file, err := os.Open(p.path)
		if err != nil {
			t.Fatal(err)
		}
		events := map[string]eventLine{}
		scan := bufio.NewScanner(file)
		for scan.Scan() {
			var event eventLine
			if err := json.Unmarshal(scan.Bytes(), &event); err != nil {
				t.Fatal(err)
			}
			events[event.Event] = event
		}
		_ = file.Close()
		if err := scan.Err(); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"clock", "prepare", "scheduled", "trigger"} {
			if events[kind].Event == "" {
				t.Fatalf("%s missing %s", p.path, kind)
			}
		}
		starts = append(starts, events["scheduled"].ServerStart)
		dispatchError := time.Duration(events["trigger"].LocalTrigger - offsets[i].Nanoseconds() - events["scheduled"].ServerStart)
		if dispatchError < -250*time.Millisecond || dispatchError > 250*time.Millisecond {
			t.Fatalf("timer dispatch error for %s: %s", p.path, dispatchError)
		}
		if p == alice && events["drift"].Action != "DRIFT_ACTION_SUGGEST_SEEK" {
			t.Fatalf("host missing drift assessment: %s", p.path)
		}
	}
	if starts[0] != starts[1] || starts[1] != starts[2] {
		t.Fatalf("different schedule timestamps: %v", starts)
	}
}
