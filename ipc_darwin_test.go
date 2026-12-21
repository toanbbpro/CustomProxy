//go:build darwin

package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func shortTempSocket(t *testing.T) string {
	t.Helper()
	// macOS sockaddr_un.sun_path max is 104 bytes; t.TempDir() can exceed this.
	dir, err := os.MkdirTemp("/tmp", "cp-")
	if err != nil {
		t.Fatalf("MkdirTemp failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func TestServiceIPCAuthAndStatus(t *testing.T) {
	origSock := serviceSocketPath
	serviceSocketPath = shortTempSocket(t)
	defer func() { serviceSocketPath = origSock }()

	const token = "test-secret-token-123456"
	l, err := net.Listen("unix", serviceSocketPath)
	if err != nil {
		t.Fatalf("listen unix failed: %v", err)
	}
	defer l.Close()

	srv := &http.Server{Handler: newServiceIPCHandler(token)}
	defer srv.Close()
	go func() { _ = srv.Serve(l) }()

	client := newUnixHTTPClient()

	// 1. Missing token must return 401
	reqUnauth, _ := http.NewRequest(http.MethodGet, "http://unix/status", nil)
	resp, err := client.Do(reqUnauth)
	if err != nil {
		t.Fatalf("unauth request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 2. Wrong token must return 401
	reqWrong, _ := http.NewRequest(http.MethodGet, "http://unix/status", nil)
	reqWrong.Header.Set("X-CustomProxy-Token", "wrong-token")
	resp, err = client.Do(reqWrong)
	if err != nil {
		t.Fatalf("wrong-token request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", resp.StatusCode)
	}

	// 3. Valid token must return 200 and JSON status
	reqOK, _ := http.NewRequest(http.MethodGet, "http://unix/status", nil)
	reqOK.Header.Set("X-CustomProxy-Token", token)
	resp, err = client.Do(reqOK)
	if err != nil {
		t.Fatalf("valid-token request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d", resp.StatusCode)
	}
}

func TestServiceIPCEndToEndLifecycle(t *testing.T) {
	tmp := t.TempDir()
	origSock := serviceSocketPath
	origDataDir := customAppDataDir
	origHosts := hostsFilePath
	origSteam := isSteamEnabled
	origLogging := isLogging
	defer func() {
		stopServiceIPC()
		serviceSocketPath = origSock
		customAppDataDir = origDataDir
		hostsFilePath = origHosts
		isSteamEnabled = origSteam
		isLogging = origLogging
	}()

	customAppDataDir = filepath.Join(tmp, "appdata")
	if err := os.MkdirAll(customAppDataDir, 0755); err != nil {
		t.Fatalf("mkdir appdata failed: %v", err)
	}
	serviceSocketPath = shortTempSocket(t)
	hostsFilePath = filepath.Join(tmp, "hosts")
	if err := os.WriteFile(hostsFilePath, []byte("127.0.0.1 localhost\n"), 0644); err != nil {
		t.Fatalf("seed hosts failed: %v", err)
	}

	isSteamEnabled = false
	isLogging = false

	if err := startServiceIPC(); err != nil {
		t.Fatalf("startServiceIPC failed: %v", err)
	}

	if !isServiceIPCReady() {
		t.Fatalf("expected isServiceIPCReady() = true after startServiceIPC")
	}

	// Save domains over IPC and verify domains.txt + hosts file
	if err := callServiceIPC("POST", "/save-domains", map[string][]string{
		"domains": {"store.steampowered.com", "steamcommunity.com"},
	}, nil); err != nil {
		t.Fatalf("/save-domains failed: %v", err)
	}

	domainsRaw, err := os.ReadFile(filepath.Join(customAppDataDir, "domains.txt"))
	if err != nil {
		t.Fatalf("read domains.txt failed: %v", err)
	}
	if string(domainsRaw) != "store.steampowered.com\nsteamcommunity.com" {
		t.Fatalf("unexpected domains.txt content: %q", string(domainsRaw))
	}

	hostsRaw, err := os.ReadFile(hostsFilePath)
	if err != nil {
		t.Fatalf("read temp hosts failed: %v", err)
	}
	hostsStr := string(hostsRaw)
	if !strings.Contains(hostsStr, "127.0.0.1 store.steampowered.com # CustomProxy") ||
		!strings.Contains(hostsStr, "127.0.0.1 localhost") {
		t.Fatalf("unexpected hosts content: %q", hostsStr)
	}

	// Toggle steam & logging over IPC and verify /status reflects them
	if err := callServiceIPC("POST", "/toggle-steam", map[string]bool{"enable": true}, nil); err != nil {
		t.Fatalf("/toggle-steam failed: %v", err)
	}
	if err := callServiceIPC("POST", "/toggle-logging", map[string]bool{"enable": true}, nil); err != nil {
		t.Fatalf("/toggle-logging failed: %v", err)
	}

	var st serviceStatusResponse
	if err := callServiceIPC("GET", "/status", nil, &st); err != nil {
		t.Fatalf("/status failed: %v", err)
	}
	if !st.Running || !st.Steam || !st.Logging {
		t.Fatalf("unexpected status after toggles: %+v", st)
	}

	// Turn logging back off so no log file stays open in t.TempDir()
	if err := callServiceIPC("POST", "/toggle-logging", map[string]bool{"enable": false}, nil); err != nil {
		t.Fatalf("/toggle-logging off failed: %v", err)
	}

	stopServiceIPC()
	if isServiceIPCReady() {
		t.Fatalf("expected isServiceIPCReady() = false after stopServiceIPC")
	}
}

func TestIsServiceIPCReady_MissingSocket(t *testing.T) {
	origSock := serviceSocketPath
	serviceSocketPath = filepath.Join(t.TempDir(), "nonexistent.sock")
	defer func() { serviceSocketPath = origSock }()

	if isServiceIPCReady() {
		t.Fatalf("expected isServiceIPCReady() = false when socket is absent")
	}
}

func TestCleanDomainLines(t *testing.T) {
	got := cleanDomainLines("https://Store.SteamPowered.com/app/730\nsteamcommunity.com\nhttps://store.steampowered.com/login\n")
	if len(got) != 2 || got[0] != "store.steampowered.com" || got[1] != "steamcommunity.com" {
		t.Fatalf("unexpected cleanDomainLines result: %v", got)
	}
}
