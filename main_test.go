package main

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	tfaddr "github.com/hashicorp/terraform-registry-address"
)

func TestServeOptsAddress(t *testing.T) {
	for _, debug := range []bool{false, true} {
		opts := serveOpts(debug)
		if opts.Address == "" {
			t.Fatalf("debug=%v: ServeOpts.Address is empty; terraform-plugin-framework refuses to serve without it", debug)
		}
		if _, err := tfaddr.ParseProviderSource(opts.Address); err != nil {
			t.Fatalf("debug=%v: ServeOpts.Address %q is not a valid provider address: %s", debug, opts.Address, err)
		}
		if opts.Debug != debug {
			t.Errorf("debug=%v: ServeOpts.Debug = %v", debug, opts.Debug)
		}
	}
}

// TestProviderBinaryHandshake builds the provider and starts it the way
// Terraform does, checking that it completes the go-plugin handshake rather
// than exiting at startup.
func TestProviderBinaryHandshake(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the provider binary; skipped in -short mode")
	}

	bin := filepath.Join(t.TempDir(), "terraform-provider-drp")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatalf("build provider: %s", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(),
		"TF_PLUGIN_MAGIC_COOKIE=d602bf8f470bc67ca7faa0386276bbdd4330efaf76d1a219cb4d6991ca9872b2",
		"PLUGIN_PROTOCOL_VERSIONS=6",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr safeBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start provider: %s", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	// go-plugin prints "CORE-VERSION|APP-VERSION|NETWORK|ADDR|PROTOCOL" once
	// the provider is serving, e.g. "1|6|unix|/tmp/plugin123|grpc|".
	line := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(stdout)
		if s.Scan() {
			line <- s.Text()
		}
		close(line)
	}()

	handshake := regexp.MustCompile(`^1\|6\|(unix|tcp)\|[^|]+\|grpc\|`)
	select {
	case l, ok := <-line:
		if !ok || !handshake.MatchString(l) {
			t.Fatalf("provider did not complete the plugin handshake: stdout %q, stderr %q", l, stderr.String())
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for the plugin handshake; stderr %q", stderr.String())
	}
}

// safeBuffer is a bytes.Buffer that is safe to write from the process and read
// from the test at the same time.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
