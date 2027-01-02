package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/websocket"
	"golang.org/x/sys/unix"
)

const lightPandaSHA256 = "a7b96c2317f02e88c268587a1907834b88dcb89705d402bdd8928620202cb060"

type lightPanda struct {
	binary *os.File
}

func findLightPanda(ctx context.Context) (*lightPanda, error) {
	if runtime.GOARCH != "amd64" {
		return nil, errors.New("LightPanda rendering requires Linux x86-64")
	}
	path := os.Getenv("TOKEN_CACHE_LIGHTPANDA")
	if path == "" {
		var err error
		path, err = exec.LookPath("lightpanda")
		if err != nil {
			return nil, errors.New("set TOKEN_CACHE_LIGHTPANDA to the official LightPanda 1.0.12 Linux x86-64 executable")
		}
	}
	source, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open LightPanda executable: %w", err)
	}
	defer source.Close()
	const size = 79492424
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return nil, errors.New("LightPanda executable does not match the pinned 1.0.12 Linux x86-64 artifact")
	}

	// Execute the exact verified bytes even if the configured path is writable.
	fd, err := unix.MemfdCreate("token-cache-lightpanda", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, fmt.Errorf("create verified LightPanda image: %w", err)
	}
	image := os.NewFile(uintptr(fd), "LightPanda")
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(image, digest), io.LimitReader(source, size+1))
	if err != nil || n != size || hex.EncodeToString(digest.Sum(nil)) != lightPandaSHA256 {
		image.Close()
		return nil, errors.New("LightPanda executable does not match the pinned 1.0.12 Linux x86-64 SHA-256")
	}
	if _, err := unix.FcntlInt(image.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL); err != nil {
		image.Close()
		return nil, fmt.Errorf("seal verified LightPanda image: %w", err)
	}
	if err := ctx.Err(); err != nil {
		image.Close()
		return nil, err
	}
	return &lightPanda{binary: image}, nil
}

func (b *lightPanda) close() {
	b.binary.Close()
}

func (b *lightPanda) render(ctx context.Context, target *url.URL, rules []robotRule, policy renderPolicy) (string, error) {
	profile, err := os.MkdirTemp("/tmp", "token-cache-lp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(profile)
	socketPath := filepath.Join(profile, "cdp.sock")
	args := []string{
		"serve", "--unix-socket", socketPath, "--disable-metrics", "--cdp-max-connections", "1",
		"--remote-allow-origins", "http://localhost", "--user-agent", renderUserAgent,
		"--ws-max-concurrent", "0", "--load-resources", "stylesheet",
		"--http-connect-timeout", "1500", "--http-timeout", "3000", "--http-max-response-size", "1048576",
		"--http-max-concurrent", "4", "--v8-max-heap-mb", "64", "--watchdog-ms", "2500",
	}
	if !policy.testLoopback {
		cidrs := make([]string, 0, len(nonPublicRenderNets))
		for _, prefix := range nonPublicRenderNets {
			cidrs = append(cidrs, prefix.String())
		}
		args = append(args, "--block-private-networks", "--block-cidrs", strings.Join(cidrs, ","))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/proc/self/fd/3", args...)
	cmd.Dir = profile
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + profile, "LIGHTPANDA_DISABLE_TELEMETRY=true"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.ExtraFiles = []*os.File{b.binary}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start verified LightPanda: %w", err)
	}
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		cancel()
	}()

	// Keep the socket open until the process has stopped so teardown never
	// releases a paused request by dropping its controller first.
	ws, err := dialRenderCDP(ctx, socketPath)
	var body string
	if err == nil {
		body, err = renderCDP(ctx, ws, target, rules)
	}
	contextErr := ctx.Err()
	killErr := cmd.Process.Kill()
	exitErr := <-exited
	if ws != nil {
		ws.Close()
	}
	if err != nil {
		return "", err
	}
	var status *exec.ExitError
	if contextErr != nil || killErr != nil || !errors.As(exitErr, &status) ||
		status.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		return "", errors.New("LightPanda exited before capture completed")
	}
	return body, nil
}

func dialRenderCDP(ctx context.Context, path string) (*websocket.Conn, error) {
	config, err := websocket.NewConfig("ws://localhost/", "http://localhost")
	if err != nil {
		return nil, err
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	startup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dialer := net.Dialer{}
	for {
		conn, err := dialer.DialContext(startup, "unix", path)
		if err == nil {
			deadline, _ := startup.Deadline()
			conn.SetDeadline(deadline)
			ws, err := websocket.NewClient(config, conn)
			if err != nil {
				conn.Close()
				return nil, fmt.Errorf("connect to LightPanda CDP: %w", err)
			}
			deadline, ok := ctx.Deadline()
			if !ok {
				conn.Close()
				return nil, errors.New("LightPanda requires a render deadline")
			}
			ws.SetDeadline(deadline)
			ws.MaxPayloadBytes = 8 * renderMaxBytes
			return ws, nil
		}
		select {
		case <-tick.C:
		case <-startup.Done():
			return nil, fmt.Errorf("wait for LightPanda CDP socket: %w", startup.Err())
		}
	}
}
