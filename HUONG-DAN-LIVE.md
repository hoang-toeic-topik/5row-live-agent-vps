# Hướng dẫn tự chạy live 5Row trên laptop Windows

Mọi thứ đã nằm sẵn trong `E:\project\5row`. Mỗi lần live, chỉ làm theo thứ tự dưới đây.

---

## Lần đầu (làm 1 lần duy nhất): tạo file bấm-đúp để khởi động

1. Mở **Notepad**.
2. Dán nguyên đoạn dưới vào:

```bat
@echo off
cd /d E:\project\5row\agent
tasklist | find /i "5row_tiktok_live.exe" >nul || start "" "E:\project\5row\agent\5row_tiktok_live.exe" -no-browser -config-dir E:\project\5row\config -env-file E:\project\5row\config\elevenlabs.env
timeout /t 5 >nul
powershell -NoProfile -Command "Invoke-RestMethod http://127.0.0.1:19190/api/agent/start -Method Post -Headers @{'X-5row'='1'} | Out-Null"
start "" chrome --app=http://127.0.0.1:19190/overlay --window-size=600,1080 --window-position=0,0 --force-device-scale-factor=1 --disable-features=Translate --hide-scrollbars --disable-backgrounding-occluded-windows --disable-renderer-backgrounding --disable-background-timer-throttling --disable-gpu --autoplay-policy=no-user-gesture-required --user-data-dir=E:\project\5row\chrome-overlay
echo Da khoi dong 5Row. Dong cua so nay duoc.
pause
```

3. **File → Save As**:
   - Chỗ lưu: `E:\project\5row`
   - Save as type: **All Files**
   - File name: `CHAY-5ROW.bat`
4. Chuột phải `CHAY-5ROW.bat` → **Send to → Desktop (create shortcut)** để có biểu tượng ngoài màn hình.

---

## Mỗi lần live

### Bước 1: Bấm đúp `CHAY-5ROW` trên Desktop
- Agent 5row chạy ngầm (đã kết nối sẵn 5row.online, giọng AI tiếng Việt).
- Một cửa sổ **"5Row Overlay"** hiện ra, có bàn cờ và nhạc nền nhỏ.
- **Không thu nhỏ, không đóng** cửa sổ này trong suốt buổi live. Để nó nằm sau các cửa sổ khác thì được.
- Nếu overlay hiện dòng vàng *"Bấm vào đây để bật âm thanh"* thì bấm vào dòng đó một lần.
- Nhạc nền (đàn tranh nhẹ, tự lặp, tự nhỏ lại khi AI nói): bật/tắt bằng nút **Nhạc nền** trong trang điều khiển; độ lớn là ô `musicVolume` (0–100) trong Settings.

### Bước 2: Mở TikFinity
- Mở app **TikFinity** (đã đăng nhập sẵn).
- Lần đầu: ô **"TikTok @handle"** nhập tên người dùng có @ (xem trong TikTok → Hồ sơ, dòng dưới ảnh đại diện) → **Continue**. Những lần sau TikFinity tự nhớ.
- Thấy dòng **"Event API client connected!"** là agent đã nối với TikFinity.

### Bước 3: Mở TikTok LIVE Studio
- Nguồn **chrome.exe** phải hiện bàn cờ 5Row trong khung giữa.
- Nếu khung bị **trắng/đen**: chuột phải `chrome.exe` → **Settings** → Select program chọn **"chrome.exe 5Row Overlay"** → **Apply**. Rồi chuột phải `chrome.exe` → **Full screen → Fill screen**.
- Thanh dưới: biểu tượng **loa không được gạch chéo** (nếu bị gạch thì bấm vào để bật). Không bật thì người xem không nghe nhạc và giọng AI.
- Mic: tắt nếu không nói chuyện.

### Bước 4: Bấm **Go LIVE**

### Bước 5: Kiểm tra nhanh
- Dùng điện thoại (tài khoản khác) vào live, comment **5row** → người đó lên bàn, AI đọc tiếng Việt.
- Comment tọa độ như **H8** để đánh.

---

## Khi có sự cố

| Hiện tượng | Cách xử lý |
|---|---|
| Thả tim / comment không có phản ứng (bảng xếp hạng không đổi) | Xem TikFinity đã nhập @handle và đang live chưa. Bấm đúp lại `CHAY-5ROW`. |
| Overlay báo mất kết nối / bàn cờ đứng | Đóng cửa sổ 5Row Overlay, bấm đúp lại `CHAY-5ROW`. |
| Không có tiếng | Kiểm tra loa trong LIVE Studio; bấm dòng vàng "bật âm thanh" trên overlay; âm lượng Windows không tắt. |
| Hình trên live bị trắng | Làm lại phần "khung bị trắng/đen" ở Bước 3. |
| Muốn xem trạng thái | Mở Chrome vào `http://127.0.0.1:19190` (trang điều khiển agent). |

## Thư mục quan trọng (không xóa)
- `E:\project\5row\agent`: chương trình agent
- `E:\project\5row\config`: token kết nối 5row.online và key giọng đọc ElevenLabs (**bí mật, không gửi cho ai**)
- `E:\project\5row\chrome-overlay`: dữ liệu cửa sổ overlay
- `E:\project\5row\logs`: nhật ký lỗi (gửi cho dev khi cần hỗ trợ)
