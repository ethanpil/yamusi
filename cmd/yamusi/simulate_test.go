package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// freePort returns a port whose successor is free, too.
func freePort(t *testing.T) int {
	t.Helper()
	for range 50 {
		first, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		second, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)))
		_ = first.Close()
		if err == nil {
			_ = second.Close()
			return port
		}
	}
	t.Fatal("no free ports")
	return 0
}

func TestSimulate(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	read, write := io.Pipe()
	done := make(chan int, 1)
	port := strconv.Itoa(freePort(t))
	go func() {
		done <- run(ctx, env{strings.NewReader(""), write, io.Discard, func(string) (string, bool) { return "", false }},
			[]string{"simulate", "--port", port})
		_ = write.Close()
	}()
	var addresses []string
	lines := bufio.NewScanner(read)
	for lines.Scan() {
		if list, ok := strings.CutPrefix(lines.Text(), "YAMUSI_RECEIVERS="); ok {
			addresses = strings.Split(list, ",")
			break
		}
	}
	if len(addresses) != 2 {
		t.Fatalf("addresses: %q", addresses)
	}
	go func() { _, _ = io.Copy(io.Discard, read) }()

	for i, model := range []string{"RX-A6A", "RX-S602"} {
		info, err := yxc.New(addresses[i]).GetDeviceInfo(ctx)
		if err != nil || info.Model != model {
			t.Errorf("%s: got %+v, %v", addresses[i], info, err)
		}
	}
	if code, _, stderr := runCommand(ctx, nil, "check", "--listen", "127.0.0.1:0", "--host", addresses[0]+", "+addresses[1]); code != exitFailed || !strings.Contains(stderr, "--yes") {
		t.Errorf("check without anybody there: code %d, %s", code, stderr)
	}
	if code, _, _ := runCommand(ctx, nil, "simulate", "--port", port); code != exitFailed {
		t.Errorf("a second simulation on the same ports: code %d", code)
	}

	stop()
	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("it stopped with code %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it didn't stop")
	}
	if conn, err := net.Dial("tcp", addresses[0]); err == nil {
		_ = conn.Close()
		t.Error("a receiver still runs")
	}
}
