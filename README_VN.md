<div align="center">

# 🚀 Custom Proxy

Ứng dụng quản lý và điều hướng **Custom Proxy** nhẹ, hiệu năng cao được xây dựng trên nền tảng **Go** (Backend) và **Wails** (Desktop GUI Framework).

![Wails](https://img.shields.io/badge/Wails-v2-red?style=flat-square&logo=wails)
![Go](https://img.shields.io/badge/Go-1.20+-00ADD8?style=flat-square&logo=go)
![NodeJS](https://img.shields.io/badge/Node.js-18+-339933?style=flat-square&logo=node.js)
[![License](https://img.shields.io/github/license/toanbbpro/CustomProxy?style=flat-square)](LICENSE)

**🇻🇳 Tiếng Việt** | [🇬🇧 English](README.md)

</div>

## 🚀 Tính năng chính

* **Hiệu năng cao & Mượt mà:** Sử dụng Backend Go thuần túy giúp xử lý luồng dữ liệu proxy nhanh chóng và tối ưu tài nguyên RAM/CPU.
* **Giao diện hiện đại:** Giao diện người dùng nhẹ, dễ thao tác được tích hợp qua Wails.
* **Thao tác thuận tiện:** Paste URL vào list, tự động chuyển thành domain khi ấn lưu danh sách.
* **Cấu hình linh hoạt:** Dễ dàng thêm, chỉnh sửa và chuyển đổi qua lại giữa các node Proxy.
* **Cross-platform:** Hỗ trợ đóng gói dễ dàng cho hệ điều hành Windows (và macOS/Linux).

### 📸 Screenshot

<div align="center">
  <img width="466" height="533" alt="image" src="https://github.com/user-attachments/assets/a8a0cc01-64bf-4416-b926-fe1db30e32f2" />
</div>

---

### 📥 Tải về

👉 **[Download CustomProxy-xxx.zip (GitHub Releases)](https://github.com/toanbbpro/CustomProxy/releases/latest)**

---

## 🛠️ Yêu cầu hệ thống (Prerequisites)

Để phát triển hoặc build dự án từ nguồn, máy tính của bạn cần cài đặt sẵn:

* **Go** (v1.20 trở lên)
* **Node.js** (v18 trở lên) & **npm**
* **Wails CLI** (v2.x)

Cài đặt Wails CLI nếu bạn chưa có:
```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

### 🍎 Lưu ý cho macOS (Bản chưa Notarize)

1. Mở `CustomProxy-macOS-Universal.dmg` và kéo `CustomProxy.app` vào **Applications**.
2. Nếu macOS Gatekeeper chặn khi mở lần đầu, vào **System Settings → Privacy & Security → Open Anyway**, hoặc chạy:
   ```bash
   xattr -cr /Applications/CustomProxy.app
   ```
3. `domains.txt`, `config.json` và `logs/` được lưu tại `/Library/Application Support/CustomProxy`. Khi dev UI không cần hỏi mật khẩu root: `CUSTOMPROXY_NO_ELEVATE=1 wails dev`.
