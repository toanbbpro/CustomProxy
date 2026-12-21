//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/wailsapp/wails/v2/pkg/options"
)

const (
	serviceLabel     = "com.toanbb.customproxy"
	servicePlistPath = "/Library/LaunchDaemons/com.toanbb.customproxy.plist"
	systemDataDir    = "/Library/Application Support/CustomProxy"
)

func getAppDataDir() string {
	dir := systemDataDir
	if os.Geteuid() != 0 {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dir = filepath.Join(home, "Library", "Application Support", "CustomProxy")
		}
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

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	stopProxy()
	closeLogFile()
	updateHosts(loadDomainsFromFile(), false)
	return true
}

// ================= QUYỀN ROOT / ADMIN =================
func shouldSkipElevate() bool {
	return hasFlag("--elevated") || hasFlag("--no-elevate") || os.Getenv("CUSTOMPROXY_NO_ELEVATE") == "1"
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

func platformAppOptions(opts *options.App) {}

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
	if !checkAdmin() {
		return "Cần quyền Administrator (root) để quản lý LaunchDaemon / Root privileges required"
	}

	exePath, err := os.Executable()
	if err != nil {
		return "Không lấy được đường dẫn file"
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	switch action {
	case "install":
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
	hostsPath := "/etc/hosts"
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

	_ = exec.Command("dscacheutil", "-flushcache").Run()
	_ = exec.Command("killall", "-HUP", "mDNSResponder").Run()

	writeLog(fmt.Sprintf("Đã cập nhật /etc/hosts (Tổng số domain: %d)", len(domains)))
}

func IsServiceRunning() bool {
	out, err := exec.Command("launchctl", "print", "system/"+serviceLabel).Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "state = running")
}
