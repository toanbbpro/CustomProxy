<div align="center">

# 🚀 Custom Proxy

A lightweight, high-performance **Custom Proxy** management and routing desktop application built with **Go** (Backend) and **Wails** (Desktop GUI Framework).

![Wails](https://img.shields.io/badge/Wails-v2-red?style=flat-square&logo=wails)
![Go](https://img.shields.io/badge/Go-1.20+-00ADD8?style=flat-square&logo=go)
![NodeJS](https://img.shields.io/badge/Node.js-18+-339933?style=flat-square&logo=node.js)
[![License](https://img.shields.io/github/license/toanbbpro/CustomProxy?style=flat-square)](LICENSE)

[🇻🇳 Tiếng Việt](README_VN.md) | **🇬🇧 English**

</div>

## 🚀 Key Features

* **High Performance & Lightweight:** Powered by a pure Go backend for fast proxy data handling and optimized CPU/RAM usage.
* **Modern Interface:** Sleek, user-friendly UI integrated seamlessly via Wails.
* **Instant feature:** Paste URL to list, auto change to domain when hit Save.
* **Flexible Configuration:** Easily add, edit, and switch between proxy nodes on the fly.
* **Cross-Platform:** Simple packaging and support for Windows (as well as macOS/Linux).

### 📸 Screenshot

<div align="center">
  <img width="466" height="533" alt="image" src="https://github.com/user-attachments/assets/a8a0cc01-64bf-4416-b926-fe1db30e32f2" />
</div>

---

### 📥 Download

👉 **[Download CustomProxy-xxx.zip (GitHub Releases)](https://github.com/toanbbpro/CustomProxy/releases/latest)**

---

## 🛠️ Prerequisites

To develop or build the project from source, ensure you have the following installed:

* **Go** (v1.20 or higher)
* **Node.js** (v18 or higher) & **npm**
* **Wails CLI** (v2.x)

Install Wails CLI if you haven't already:
```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

### 🍎 macOS Notes (Unsigned / Non-Notarized Builds)

1. Open `CustomProxy-macOS-Universal.dmg` and drag `CustomProxy.app` into **Applications**.
2. If macOS Gatekeeper blocks the first launch, open **System Settings → Privacy & Security → Open Anyway**, or run:
   ```bash
   xattr -cr /Applications/CustomProxy.app
   ```
3. Config, domains, and logs are stored in `/Library/Application Support/CustomProxy`. For local UI development without root prompt: `CUSTOMPROXY_NO_ELEVATE=1 wails dev`.
