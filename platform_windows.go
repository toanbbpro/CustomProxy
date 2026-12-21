//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"golang.org/x/sys/windows/svc"
)

func getAppPath(filename string) string {
	exe, err := os.Executable()
	if err != nil {
		return filename
	}
	return filepath.Join(filepath.Dir(exe), filename)
}

func readSeedDomains() []byte {
	return []byte("example.com\napi.example.com")
}

// ================= GIAO TIẾP WINDOWS SERVICE =================
type proxyService struct{}

func (m *proxyService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (ssec bool, errno uint32) {
	const cmdsAccepted = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}

	loadConfig()
	go func() {
		domains := loadDomainsFromFile()
		updateHosts(domains, true)
		runProxy()
	}()

	changes <- svc.Status{State: svc.Running, Accepts: cmdsAccepted}

	for c := range r {
		switch c.Cmd {
		case svc.Interrogate:
			changes <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			stopProxy()
			domains := loadDomainsFromFile()
			updateHosts(domains, false)
			return false, 0
		}
	}
	return false, 0
}

func tryRunAsService() bool {
	isWinService, err := svc.IsWindowsService()
	if err == nil && isWinService {
		_ = svc.Run("CustomProxyService", &proxyService{})
		return true
	}
	return false
}

// ================= ADMIN =================
func shouldSkipElevate() bool {
	return false
}

func checkAdmin() bool {
	shell32 := syscall.NewLazyDLL("shell32.dll")
	proc := shell32.NewProc("IsUserAnAdmin")
	ret, _, _ := proc.Call()
	return ret != 0
}

func elevateAdmin() {
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	verb, _ := syscall.UTF16PtrFromString("runas")
	exePtr, _ := syscall.UTF16PtrFromString(exe)
	cwdPtr, _ := syscall.UTF16PtrFromString(cwd)
	argPtr, _ := syscall.UTF16PtrFromString("")

	shell32 := syscall.NewLazyDLL("shell32.dll")
	proc := shell32.NewProc("ShellExecuteW")
	proc.Call(0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(argPtr)),
		uintptr(unsafe.Pointer(cwdPtr)),
		1,
	)
	os.Exit(0)
}

func platformAppOptions(opts *options.App) {
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	userDataPath := filepath.Join(programData, "CustomProxy_Data")
	opts.Windows = &windows.Options{WebviewUserDataPath: userDataPath}
}

func platformOpenPath(path string) {
	_ = exec.Command("explorer", path).Start()
}

func platformOpenURL(rawURL string) {
	cmd := exec.Command("cmd", "/c", "start", rawURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

func platformManageService(action string) string {
	exePath, err := os.Executable()
	if err != nil {
		return "Không lấy được đường dẫn file"
	}
	switch action {
	case "install":
		stopProxy()
		cmdStr := fmt.Sprintf(`sc create CustomProxyService binPath= "%s" start= auto`, exePath)
		cmd1 := exec.Command("cmd", "/c", cmdStr)
		cmd1.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd1.Run(); err != nil {
			runProxy()
			return "Lỗi tạo Service: " + err.Error()
		}
		cmd2 := exec.Command("cmd", "/c", "sc start CustomProxyService")
		cmd2.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd2.Run(); err != nil {
			runProxy()
			return "Đã cài Service nhưng chưa khởi động được: " + err.Error()
		}
		return "Đã cài Service thành công! / Service installed!"
	case "uninstall":
		cmd1 := exec.Command("cmd", "/c", "sc stop CustomProxyService")
		cmd1.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		_ = cmd1.Run()
		cmd2 := exec.Command("cmd", "/c", "sc delete CustomProxyService")
		cmd2.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd2.Run(); err != nil {
			return "Lỗi gỡ Service: " + err.Error()
		}
		runProxy()
		return "Đã gỡ Service thành công! / Service uninstalled!"
	default:
		return "Thao tác không hợp lệ"
	}
}

func updateHosts(domains []string, enable bool) {
	hostsPath := `C:\Windows\System32\drivers\etc\hosts`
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

	output := strings.Join(newLines, "\r\n") + "\r\n"
	_ = os.WriteFile(hostsPath, []byte(output), 0644)

	cmd := exec.Command("ipconfig", "/flushdns")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()

	writeLog(fmt.Sprintf("Đã cập nhật file hosts (Tổng số dòng: %d)", len(domains)))
}

func IsServiceRunning() bool {
	cmd := exec.Command("sc", "query", "CustomProxyService")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "RUNNING")
}
