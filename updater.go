package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	githubLatestReleaseURL = "https://api.github.com/repos/toanbbpro/CustomProxy/releases/latest"
)

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type githubRelease struct {
	TagName string        `json:"tag_name"`
	HTMLURL string        `json:"html_url"`
	Body    string        `json:"body"`
	Assets  []githubAsset `json:"assets"`
}

type UpdateInfo struct {
	HasUpdate      bool   `json:"hasUpdate"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseNotes   string `json:"releaseNotes"`
	AssetName      string `json:"assetName"`
	DownloadURL    string `json:"downloadURL"`
	ReleaseURL     string `json:"releaseURL"`
	Error          string `json:"error"`
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexAny(v, "-+"); idx != -1 {
		v = v[:idx]
	}
	return v
}

// compareVersions returns 1 if a > b, -1 if a < b, 0 if equal.
func compareVersions(a, b string) int {
	pa := strings.Split(normalizeVersion(a), ".")
	pb := strings.Split(normalizeVersion(b), ".")
	maxLen := len(pa)
	if len(pb) > maxLen {
		maxLen = len(pb)
	}
	for i := 0; i < maxLen; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va > vb {
			return 1
		}
		if va < vb {
			return -1
		}
	}
	return 0
}

func selectUpdateAsset(assets []githubAsset, targetOS string) (githubAsset, bool) {
	switch targetOS {
	case "windows":
		for _, asset := range assets {
			lower := strings.ToLower(asset.Name)
			if strings.Contains(lower, "windows") && strings.HasSuffix(lower, ".zip") {
				return asset, true
			}
		}
	case "darwin":
		for _, asset := range assets {
			lower := strings.ToLower(asset.Name)
			if strings.Contains(lower, "macos") && strings.HasSuffix(lower, ".dmg") {
				return asset, true
			}
		}
	}
	return githubAsset{}, false
}

func fetchLatestRelease() (githubRelease, error) {
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequest("GET", githubLatestReleaseURL, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "CustomProxy/"+normalizeVersion(appVersion))

	resp, err := client.Do(req)
	if err != nil {
		return githubRelease{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return githubRelease{}, fmt.Errorf("GitHub API trả về mã %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return githubRelease{}, err
	}
	return rel, nil
}

func downloadToWriter(downloadURL string, dst io.Writer) error {
	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequest("GET", downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "CustomProxy/"+normalizeVersion(appVersion))

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("tải thất bại (HTTP %d)", resp.StatusCode)
	}

	written, err := io.Copy(dst, resp.Body)
	if err != nil {
		return err
	}
	if written == 0 {
		return fmt.Errorf("file tải về rỗng")
	}
	return nil
}

func (a *App) GetAppVersion() string {
	return normalizeVersion(appVersion)
}

func (a *App) CheckForUpdate() UpdateInfo {
	cur := normalizeVersion(appVersion)
	info := UpdateInfo{
		CurrentVersion: cur,
		ReleaseURL:     "https://github.com/toanbbpro/CustomProxy/releases/latest",
	}

	rel, err := fetchLatestRelease()
	if err != nil {
		info.Error = err.Error()
		return info
	}

	latest := normalizeVersion(rel.TagName)
	info.LatestVersion = latest
	info.ReleaseNotes = strings.TrimSpace(rel.Body)
	if rel.HTMLURL != "" {
		info.ReleaseURL = rel.HTMLURL
	}

	if compareVersions(latest, cur) > 0 {
		asset, ok := selectUpdateAsset(rel.Assets, runtime.GOOS)
		if !ok {
			info.Error = fmt.Sprintf("Đã có bản v%s nhưng không tìm thấy gói cài đặt cho %s", latest, runtime.GOOS)
			return info
		}
		info.HasUpdate = true
		info.AssetName = asset.Name
		info.DownloadURL = asset.BrowserDownloadURL
	}
	return info
}

func (a *App) ApplyUpdate() string {
	info := a.CheckForUpdate()
	if info.Error != "" {
		return "Lỗi kiểm tra cập nhật: " + info.Error
	}
	if !info.HasUpdate || info.DownloadURL == "" {
		return fmt.Sprintf("Bạn đang dùng phiên bản mới nhất (v%s) / Already up to date (v%s)", info.CurrentVersion, info.CurrentVersion)
	}
	return platformUpdate(a.ctx, info.DownloadURL, info.AssetName)
}
