//go:build darwin

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var (
	serviceSocketPath = "/var/run/customproxy.sock"
	serviceIPCServer  *http.Server
	serviceIPCList    net.Listener
	serviceIPCMutex   sync.Mutex
	serviceIPCToken   string
)

type serviceStatusResponse struct {
	Running bool   `json:"running"`
	Version string `json:"version"`
	Steam   bool   `json:"steam"`
	Logging bool   `json:"logging"`
}

func serviceTokenPath() string {
	return getAppPath(".ipc_token")
}

func generateIPCToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func writeServiceToken(token string) error {
	path := serviceTokenPath()
	if err := os.WriteFile(path, []byte(token), 0640); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		// Group 80 is macOS 'admin' group
		_ = os.Chown(path, 0, 80)
	}
	return nil
}

func newServiceIPCHandler(expectedToken string) http.Handler {
	mux := http.NewServeMux()

	requireAuth := func(w http.ResponseWriter, r *http.Request) bool {
		got := r.Header.Get("X-CustomProxy-Token")
		if len(got) != len(expectedToken) || subtle.ConstantTimeCompare([]byte(got), []byte(expectedToken)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return false
		}
		return true
	}

	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireAuth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(serviceStatusResponse{
			Running: true,
			Version: normalizeVersion(appVersion),
			Steam:   isSteamEnabled,
			Logging: isLogging,
		})
	})

	mux.HandleFunc("/save-domains", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			Domains []string `json:"domains"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		clean := cleanDomainLines(strings.Join(req.Domains, "\n"))
		if err := os.WriteFile(getAppPath("domains.txt"), []byte(strings.Join(clean, "\n")), 0644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		updateHosts(clean, true)
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/toggle-logging", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			Enable bool `json:"enable"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		isLogging = req.Enable
		saveConfig()
		if req.Enable {
			writeLog("Bắt đầu ghi file Log...")
		} else {
			closeLogFile()
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/toggle-steam", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			Enable bool `json:"enable"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		isSteamEnabled = req.Enable
		saveConfig()
		updateHosts(loadDomainsFromFile(), true)
		if req.Enable {
			writeLog("Đã gộp Steam vào Proxy")
		} else {
			writeLog("Đã gỡ Steam khỏi Proxy")
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/uninstall-service", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireAuth(w, r) {
			return
		}
		if err := os.Remove(servicePlistPath); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		stopProxy()
		closeLogFile()
		updateHosts(loadDomainsFromFile(), false)
		w.WriteHeader(http.StatusOK)

		go func() {
			time.Sleep(300 * time.Millisecond)
			stopServiceIPC()
			_ = exec.Command("launchctl", "bootout", "system/"+serviceLabel).Run()
		}()
	})

	mux.HandleFunc("/apply-update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireAuth(w, r) {
			return
		}
		var req struct {
			GUIPid int `json:"guiPid"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.GUIPid <= 0 {
			http.Error(w, "invalid guiPid", http.StatusBadRequest)
			return
		}

		app := NewApp()
		info := app.CheckForUpdate()
		if info.Error != "" {
			http.Error(w, info.Error, http.StatusBadGateway)
			return
		}
		if !info.HasUpdate || info.DownloadURL == "" {
			http.Error(w, "already up to date", http.StatusConflict)
			return
		}

		if err := launchSelfUpdaterFromDMG(req.GUIPid, info.DownloadURL, info.AssetName); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	return mux
}

func startServiceIPC() error {
	serviceIPCMutex.Lock()
	defer serviceIPCMutex.Unlock()

	token, err := generateIPCToken()
	if err != nil {
		return err
	}
	if err := writeServiceToken(token); err != nil {
		return err
	}

	_ = os.Remove(serviceSocketPath)
	l, err := net.Listen("unix", serviceSocketPath)
	if err != nil {
		return err
	}

	if err := os.Chmod(serviceSocketPath, 0660); err == nil && os.Geteuid() == 0 {
		if err := os.Chown(serviceSocketPath, 0, 80); err != nil {
			_ = os.Chmod(serviceSocketPath, 0666)
		}
	}

	srv := &http.Server{Handler: newServiceIPCHandler(token)}
	serviceIPCToken = token
	serviceIPCList = l
	serviceIPCServer = srv

	go func() {
		_ = srv.Serve(l)
	}()
	return nil
}

func stopServiceIPC() {
	serviceIPCMutex.Lock()
	defer serviceIPCMutex.Unlock()

	if serviceIPCServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = serviceIPCServer.Shutdown(ctx)
		cancel()
		serviceIPCServer = nil
	}
	if serviceIPCList != nil {
		_ = serviceIPCList.Close()
		serviceIPCList = nil
	}
	_ = os.Remove(serviceSocketPath)
	_ = os.Remove(serviceTokenPath())
	serviceIPCToken = ""
}

func readServiceToken() (string, error) {
	data, err := os.ReadFile(serviceTokenPath())
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(data))
	if tok == "" {
		return "", fmt.Errorf("empty ipc token")
	}
	return tok, nil
}

func newUnixHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 120 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", serviceSocketPath)
			},
		},
	}
}

func callServiceIPC(method, endpoint string, body interface{}, out interface{}) error {
	token, err := readServiceToken()
	if err != nil {
		return err
	}

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, "http://unix"+endpoint, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-CustomProxy-Token", token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := newUnixHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("IPC %s lỗi (%d): %s", endpoint, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func isServiceIPCReady() bool {
	if _, err := os.Stat(serviceSocketPath); err != nil {
		return false
	}
	var st serviceStatusResponse
	if err := callServiceIPC("GET", "/status", nil, &st); err != nil {
		return false
	}
	return st.Running
}
