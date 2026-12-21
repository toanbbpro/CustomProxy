//go:build darwin

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	serviceLabel     = "com.toanbb.customproxy"
	servicePlistPath = "/Library/LaunchDaemons/com.toanbb.customproxy.plist"
)

var (
	systemDataDir    = "/Library/Application Support/CustomProxy"
	hostsFilePath    = "/etc/hosts"
	customAppDataDir = ""
)

func getAppDataDir() string {
	if customAppDataDir != "" {
		_ = os.MkdirAll(customAppDataDir, 0755)
		return customAppDataDir
	}
	if os.Geteuid() == 0 || IsServiceRunning() {
		_ = os.MkdirAll(systemDataDir, 0755)
		return systemDataDir
	}
	if _, err := os.Stat(filepath.Join(systemDataDir, "domains.txt")); err == nil {
		return systemDataDir
	}
	dir := systemDataDir
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dir = filepath.Join(home, "Library", "Application Support", "CustomProxy")
	}
	_ = os.MkdirAll(dir, 0755)
	return dir
}

func getAppPath(filename string) string {
	return filepath.Join(getAppDataDir(), filename)
}

func readSeedDomains() []byte {
	if exe, err := os.Executable(); err == nil {
		candidates := []string{
			filepath.Join(filepath.Dir(exe), "domains.txt"),
			filepath.Join(filepath.Dir(exe), "..", "Resources", "domains.txt"),
		}
		for _, p := range candidates {
			if data, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(data))) > 0 {
				return data
			}
		}
	}
	return []byte("example.com\napi.example.com")
}

func hasFlag(flag string) bool {
	for _, arg := range os.Args[1:] {
		if arg == flag {
			return true
		}
	}
	return false
}

// ================= GIAO TIẾP MACOS LAUNCHDAEMON =================
func tryRunAsService() bool {
	if !hasFlag("--service") {
		return false
	}

	loadConfig()
	domains := loadDomainsFromFile()
	updateHosts(domains, true)
	runProxy()
	if err := startServiceIPC(); err != nil {
		writeLog("[IPC-ERR] Không thể khởi tạo IPC socket: " + err.Error())
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	stopServiceIPC()
	stopProxy()
	closeLogFile()
	updateHosts(loadDomainsFromFile(), false)
	return true
}

// ================= QUYỀN ROOT / ADMIN =================
func shouldSkipElevate() bool {
	return hasFlag("--elevated") || hasFlag("--no-elevate") || os.Getenv("CUSTOMPROXY_NO_ELEVATE") == "1" || isServiceIPCReady()
}

func checkAdmin() bool {
	return os.Geteuid() == 0
}

func elevateAdmin() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	script := `on run argv
	do shell script (quoted form of item 1 of argv) & " --elevated >/dev/null 2>&1 &" with administrator privileges
end run`
	cmd := exec.Command("osascript", "-e", script, exe)
	_ = cmd.Run()
	os.Exit(0)
}

func platformAppOptions(opts *options.App) {
	appMenu := menu.NewMenu()
	appMenu.Append(menu.AppMenu())
	appMenu.Append(menu.EditMenu())
	opts.Menu = appMenu
}

func platformOpenPath(path string) {
	_ = exec.Command("open", path).Start()
}

func platformOpenURL(rawURL string) {
	_ = exec.Command("open", rawURL).Start()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

func buildLaunchDaemonPlist(exePath, logPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>--service</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, xmlEscape(serviceLabel), xmlEscape(exePath), xmlEscape(logPath), xmlEscape(logPath))
}

func platformManageService(action string) string {
	switch action {
	case "install":
		if isServiceIPCReady() {
			return "LaunchDaemon đang hoạt động! / Service is already running!"
		}
		if !checkAdmin() {
			return "Cần quyền Administrator (root) để cài LaunchDaemon / Root privileges required"
		}

		exePath, err := os.Executable()
		if err != nil {
			return "Không lấy được đường dẫn file"
		}
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
			exePath = resolved
		}

		logDir := getAppPath("logs")
		_ = os.MkdirAll(logDir, 0755)
		serviceLog := filepath.Join(logDir, "service.log")
		plistContent := buildLaunchDaemonPlist(exePath, serviceLog)

		stopProxy()

		_ = exec.Command("launchctl", "bootout", "system/"+serviceLabel).Run()
		_ = exec.Command("launchctl", "unload", "-w", servicePlistPath).Run()

		if err := os.WriteFile(servicePlistPath, []byte(plistContent), 0644); err != nil {
			runProxy()
			return "Lỗi ghi LaunchDaemon plist: " + err.Error()
		}

		cmd := exec.Command("launchctl", "bootstrap", "system", servicePlistPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			fallback := exec.Command("launchctl", "load", "-w", servicePlistPath)
			if out2, err2 := fallback.CombinedOutput(); err2 != nil {
				runProxy()
				return fmt.Sprintf("Lỗi khởi động Service: %v (%s / %s)", err2, strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
			}
		}
		return "Đã cài LaunchDaemon thành công! / Service installed!"
	case "uninstall":
		if !checkAdmin() {
			if isServiceIPCReady() {
				if err := callServiceIPC("POST", "/uninstall-service", nil, nil); err != nil {
					return "Lỗi gỡ LaunchDaemon: " + err.Error()
				}
				return "Đã gỡ LaunchDaemon thành công! Mở lại app để chạy chế độ thủ công. / Service uninstalled! Reopen app for standalone mode."
			}
			return "Cần quyền Administrator (root) để gỡ LaunchDaemon / Root privileges required"
		}
		_ = exec.Command("launchctl", "bootout", "system/"+serviceLabel).Run()
		_ = exec.Command("launchctl", "unload", "-w", servicePlistPath).Run()
		if err := os.Remove(servicePlistPath); err != nil && !os.IsNotExist(err) {
			return "Lỗi gỡ LaunchDaemon: " + err.Error()
		}
		runProxy()
		return "Đã gỡ LaunchDaemon thành công! / Service uninstalled!"
	default:
		return "Thao tác không hợp lệ"
	}
}

func updateHosts(domains []string, enable bool) {
	hostsPath := hostsFilePath
	content, err := os.ReadFile(hostsPath)
	if err != nil {
		writeLog("Lỗi đọc file hosts: " + err.Error())
		return
	}

	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	var newLines []string
	for _, line := range lines {
		if !strings.Contains(line, "# CustomProxy") {
			newLines = append(newLines, line)
		}
	}

	if enable {
		active := append([]string{}, domains...)
		if isSteamEnabled {
			active = append(active, steamDomains...)
		}
		set := make(map[string]bool)
		for _, d := range active {
			d = strings.TrimSpace(d)
			if d != "" && !set[d] {
				set[d] = true
				newLines = append(newLines, fmt.Sprintf("127.0.0.1 %s # CustomProxy", d))
			}
		}
	}

	for len(newLines) > 0 && newLines[len(newLines)-1] == "" {
		newLines = newLines[:len(newLines)-1]
	}
	output := strings.Join(newLines, "\n") + "\n"
	if err := os.WriteFile(hostsPath, []byte(output), 0644); err != nil {
		writeLog("Lỗi ghi /etc/hosts: " + err.Error())
		return
	}

	if hostsPath == "/etc/hosts" {
		_ = exec.Command("dscacheutil", "-flushcache").Run()
		_ = exec.Command("killall", "-HUP", "mDNSResponder").Run()
	}

	writeLog(fmt.Sprintf("Đã cập nhật /etc/hosts (Tổng số domain: %d)", len(domains)))
}

func IsServiceRunning() bool {
	out, err := exec.Command("launchctl", "print", "system/"+serviceLabel).Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "state = running")
}

func getConsoleSessionUser() (string, string) {
	uidOut, err := exec.Command("stat", "-f", "%u", "/dev/console").Output()
	if err != nil {
		return "", ""
	}
	userOut, err := exec.Command("stat", "-f", "%Su", "/dev/console").Output()
	if err != nil {
		return "", ""
	}
	uid := strings.TrimSpace(string(uidOut))
	user := strings.TrimSpace(string(userOut))
	if uid == "" || uid == "0" || user == "" || user == "root" || user == "loginwindow" {
		return "", ""
	}
	return uid, user
}

func runInConsoleSession(stdinText string, args ...string) (string, error) {
	uid, user := getConsoleSessionUser()
	if uid == "" {
		return "", fmt.Errorf("no active console user")
	}

	// launchctl asuser MUST run as root before dropping privileges with sudo -u
	candidates := [][]string{
		append([]string{"/bin/launchctl", "asuser", uid, "/usr/bin/sudo", "-n", "-u", user}, args...),
		append([]string{"/bin/launchctl", "asuser", uid}, args...),
	}

	var lastErr error
	for _, argv := range candidates {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
		if stdinText != "" {
			cmd.Stdin = strings.NewReader(stdinText)
		}
		out, err := cmd.Output()
		if err == nil {
			return string(out), nil
		}
		lastErr = err
	}
	return "", lastErr
}

func platformGetClipboardText(ctx context.Context) string {
	if os.Geteuid() != 0 && ctx != nil {
		if text, err := wailsRuntime.ClipboardGetText(ctx); err == nil && text != "" {
			return text
		}
	}

	if os.Geteuid() == 0 {
		if out, err := runInConsoleSession("", "/usr/bin/pbpaste"); err == nil && out != "" {
			return out
		}
		if out, err := runInConsoleSession("", "/usr/bin/osascript", "-e", "the clipboard as text"); err == nil && out != "" {
			return strings.TrimRight(out, "\r\n")
		}
	}

	cmd := exec.Command("/usr/bin/pbpaste")
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
	if out, err := cmd.Output(); err == nil {
		return string(out)
	}
	return ""
}

func platformSetClipboardText(ctx context.Context, text string) {
	if os.Geteuid() != 0 && ctx != nil {
		if err := wailsRuntime.ClipboardSetText(ctx, text); err == nil {
			return
		}
	}

	if os.Geteuid() == 0 {
		if _, err := runInConsoleSession(text, "/usr/bin/pbcopy"); err == nil {
			return
		}
	}

	cmd := exec.Command("/usr/bin/pbcopy")
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
	cmd.Stdin = strings.NewReader(text)
	_ = cmd.Run()
}

func platformApplyDomains(cleanDomains []string) error {
	if checkAdmin() {
		cleanedText := strings.Join(cleanDomains, "\n")
		if err := os.WriteFile(getAppPath("domains.txt"), []byte(cleanedText), 0644); err != nil {
			return err
		}
		updateHosts(cleanDomains, true)
		return nil
	}
	if isServiceIPCReady() {
		return callServiceIPC("POST", "/save-domains", map[string][]string{"domains": cleanDomains}, nil)
	}
	return fmt.Errorf("cần quyền Administrator hoặc cài Service")
}

func platformSetLogging(enable bool) error {
	if checkAdmin() {
		isLogging = enable
		saveConfig()
		if enable {
			writeLog("Bắt đầu ghi file Log...")
		} else {
			closeLogFile()
		}
		return nil
	}
	if isServiceIPCReady() {
		if err := callServiceIPC("POST", "/toggle-logging", map[string]bool{"enable": enable}, nil); err != nil {
			return err
		}
		isLogging = enable
		return nil
	}
	return fmt.Errorf("cần quyền Administrator hoặc cài Service")
}

func platformSetSteamProxy(enable bool) error {
	if checkAdmin() {
		isSteamEnabled = enable
		saveConfig()
		domains := loadDomainsFromFile()
		updateHosts(domains, true)
		if enable {
			writeLog("Đã gộp Steam vào Proxy")
		} else {
			writeLog("Đã gỡ Steam khỏi Proxy")
		}
		return nil
	}
	if isServiceIPCReady() {
		if err := callServiceIPC("POST", "/toggle-steam", map[string]bool{"enable": enable}, nil); err != nil {
			return err
		}
		isSteamEnabled = enable
		return nil
	}
	return fmt.Errorf("cần quyền Administrator hoặc cài Service")
}

func platformSyncConfig() {
	if checkAdmin() || !isServiceIPCReady() {
		return
	}
	var st serviceStatusResponse
	if err := callServiceIPC("GET", "/status", nil, &st); err == nil {
		isSteamEnabled = st.Steam
		isLogging = st.Logging
	}
}

func launchSelfUpdaterFromDMG(waitPID int, downloadURL, assetName string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("không lấy được đường dẫn file thực thi: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	appBundlePath := filepath.Clean(filepath.Join(filepath.Dir(exePath), "..", ".."))
	if !strings.HasSuffix(appBundlePath, ".app") {
		return fmt.Errorf("chỉ hỗ trợ tự cập nhật khi chạy từ .app bundle")
	}

	tmpDir, err := os.MkdirTemp("", "customproxy-update-*")
	if err != nil {
		return fmt.Errorf("không tạo được thư mục tạm: %w", err)
	}

	dmgPath := filepath.Join(tmpDir, assetName)
	f, err := os.Create(dmgPath)
	if err != nil {
		return fmt.Errorf("không tạo được file tải về: %w", err)
	}
	dlErr := downloadToWriter(downloadURL, f)
	_ = f.Close()
	if dlErr != nil {
		return fmt.Errorf("lỗi tải bản cập nhật: %w", dlErr)
	}

	mountDir := filepath.Join(tmpDir, "mnt")
	_ = os.MkdirAll(mountDir, 0755)

	consoleUID, consoleUser := getConsoleSessionUser()

	scriptPath := filepath.Join(tmpDir, "apply_update.sh")
	script := `#!/bin/sh
PID="$1"
DMG="$2"
APP_DEST="$3"
MOUNT_DIR="$4"
TMP_DIR="$5"
SERVICE_LABEL="$6"
SERVICE_PLIST="$7"
EXE_NAME="$8"
CONSOLE_UID="$9"
CONSOLE_USER="${10}"

if [ -n "$PID" ] && [ "$PID" -gt 0 ] 2>/dev/null; then
  while kill -0 "$PID" 2>/dev/null; do
    sleep 0.3
  done
fi

WAS_SERVICE=0
if launchctl print "system/$SERVICE_LABEL" >/dev/null 2>&1; then
  WAS_SERVICE=1
  launchctl bootout "system/$SERVICE_LABEL" >/dev/null 2>&1 || true
  launchctl unload -w "$SERVICE_PLIST" >/dev/null 2>&1 || true
fi

if hdiutil attach "$DMG" -nobrowse -readonly -mountpoint "$MOUNT_DIR" >/dev/null 2>&1; then
  SRC_APP=$(find "$MOUNT_DIR" -maxdepth 1 -name "*.app" | head -n 1)
  if [ -n "$SRC_APP" ]; then
    rm -rf "$APP_DEST"
    ditto "$SRC_APP" "$APP_DEST"
    xattr -cr "$APP_DEST" >/dev/null 2>&1 || true
  fi
  hdiutil detach "$MOUNT_DIR" -force >/dev/null 2>&1 || true
fi

if [ "$WAS_SERVICE" -eq 1 ] && [ -f "$SERVICE_PLIST" ]; then
  launchctl bootstrap system "$SERVICE_PLIST" >/dev/null 2>&1 || \
    launchctl load -w "$SERVICE_PLIST" >/dev/null 2>&1 || true
  sleep 1
  if [ -n "$CONSOLE_UID" ] && [ -n "$CONSOLE_USER" ]; then
    /bin/launchctl asuser "$CONSOLE_UID" /usr/bin/sudo -n -u "$CONSOLE_USER" open -n "$APP_DEST" >/dev/null 2>&1 || \
      open -n "$APP_DEST" >/dev/null 2>&1 || true
  else
    open -n "$APP_DEST" >/dev/null 2>&1 || true
  fi
else
  APP_BIN="$APP_DEST/Contents/MacOS/$EXE_NAME"
  if [ -x "$APP_BIN" ]; then
    "$APP_BIN" --elevated >/dev/null 2>&1 &
  else
    open -n "$APP_DEST" >/dev/null 2>&1 || true
  fi
fi

sleep 2
rm -rf "$TMP_DIR"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0755); err != nil {
		return fmt.Errorf("lỗi tạo script cập nhật: %w", err)
	}

	cmd := exec.Command("/bin/sh", scriptPath,
		fmt.Sprintf("%d", waitPID),
		dmgPath,
		appBundlePath,
		mountDir,
		tmpDir,
		serviceLabel,
		servicePlistPath,
		filepath.Base(exePath),
		consoleUID,
		consoleUser,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("lỗi khởi chạy bộ cập nhật: %w", err)
	}
	return nil
}

func platformUpdate(ctx context.Context, downloadURL, assetName string) string {
	if !checkAdmin() {
		if isServiceIPCReady() {
			if err := callServiceIPC("POST", "/apply-update", map[string]int{"guiPid": os.Getpid()}, nil); err != nil {
				return "Lỗi cập nhật qua Service: " + err.Error()
			}
			go func() {
				time.Sleep(350 * time.Millisecond)
				if ctx != nil {
					wailsRuntime.Quit(ctx)
				} else {
					os.Exit(0)
				}
			}()
			return "Đang cài bản cập nhật và khởi động lại... / Installing update & restarting..."
		}
		return "Cần quyền Administrator (root) để tự động cập nhật / Root privileges required to auto-update"
	}

	if err := launchSelfUpdaterFromDMG(os.Getpid(), downloadURL, assetName); err != nil {
		if strings.Contains(err.Error(), ".app bundle") {
			platformOpenURL("https://github.com/toanbbpro/CustomProxy/releases/latest")
			return "Chỉ hỗ trợ tự cập nhật khi chạy từ .app bundle. Đã mở trang Releases!"
		}
		return "Lỗi cập nhật: " + err.Error()
	}

	go func() {
		time.Sleep(350 * time.Millisecond)
		if ctx != nil {
			wailsRuntime.Quit(ctx)
		} else {
			os.Exit(0)
		}
	}()

	return "Đang cài bản cập nhật và khởi động lại... / Installing update & restarting..."
}
