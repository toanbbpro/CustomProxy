package main

import (
	"bytes"
	"io"
	"net"
	"testing"
)

func TestSendClientHelloChunked(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	errCh := make(chan error, 1)

	go func() {
		errCh <- sendClientHelloChunked(client, payload)
		client.Close()
	}()

	received := make([]byte, len(payload))
	_, err := io.ReadFull(server, received)
	if err != nil {
		t.Fatalf("Lỗi đọc từ pipe: %v", err)
	}

	if sendErr := <-errCh; sendErr != nil {
		t.Fatalf("sendClientHelloChunked lỗi: %v", sendErr)
	}

	if !bytes.Equal(received, payload) {
		t.Fatalf("Dữ liệu nhận được không khớp: got %s, want %s", received, payload)
	}
}

func TestExtractSNI_InvalidData(t *testing.T) {
	if got := extractSNI([]byte{}); got != "" {
		t.Errorf("Mong đợi rỗng với payload rỗng, nhận: %q", got)
	}
	if got := extractSNI([]byte{0x16, 0x03, 0x01}); got != "" {
		t.Errorf("Mong đợi rỗng với payload thiếu, nhận: %q", got)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.4.2", "1.4.1", 1},
		{"1.4.1", "v1.4.2", -1},
		{"v1.4.2", "1.4.2", 0},
		{"1.5", "1.4.9", 1},
		{"2.0.0", "1.99.99", 1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSelectUpdateAsset(t *testing.T) {
	assets := []githubAsset{
		{Name: "CustomProxy-Windows-x64.msi", BrowserDownloadURL: "https://example.com/win.msi"},
		{Name: "CustomProxy-Windows-x64.zip", BrowserDownloadURL: "https://example.com/win.zip"},
		{Name: "CustomProxy-macOS-Universal.dmg", BrowserDownloadURL: "https://example.com/mac.dmg"},
		{Name: "CustomProxy-macOS-Universal.pkg", BrowserDownloadURL: "https://example.com/mac.pkg"},
	}

	winAsset, ok := selectUpdateAsset(assets, "windows")
	if !ok || winAsset.Name != "CustomProxy-Windows-x64.zip" {
		t.Fatalf("windows asset = (%+v, %v), want CustomProxy-Windows-x64.zip", winAsset, ok)
	}

	macAsset, ok := selectUpdateAsset(assets, "darwin")
	if !ok || macAsset.Name != "CustomProxy-macOS-Universal.dmg" {
		t.Fatalf("darwin asset = (%+v, %v), want CustomProxy-macOS-Universal.dmg", macAsset, ok)
	}
}
