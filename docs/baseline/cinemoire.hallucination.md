---
baseline_schema: "3.1.0"
pack: "cinemoire"
document: "hallucination"
status: "active"
updated: "2026-12-18"
code_ref: "unknown"
---

# Cinemoire - Hallucination

## Entry index

| ID | About | Status | Related |
|---|---|---|---|
| CNM-D1 | Core feature scope | closed | - |
| CNM-D2 | Google sign-in model | closed | CNM-Q1 |
| CNM-D3 | Local file handling after upload | closed | CNM-Q2 |
| CNM-D4 | Tech stack | closed | - |
| CNM-D5 | Product name and spelling | closed | - |
| CNM-D6 | Sketch approval before UI code | closed | - |
| CNM-Q1 | obs-websocket default | closed | CNM-D2 |
| CNM-Q2 | Failed or rejected YouTube processing | closed | CNM-D3 |
| CNM-Q3 | Title format | closed | CNM-D1 |
| CNM-D7 | Consent screen stays in Testing | closed | CNM-D2 |
| CNM-D8 | obs-websocket integration is not in Phase 4 | closed | CNM-Q1 |
| CNM-D9 | Start with Windows, on by default | closed | CNM-D1 |
| CNM-D10 | Sign-in step shows the YouTube channel title | closed | CNM-D6 |
| CNM-D11 | Settings window sketch | closed | CNM-D6, CNM-D9 |
| CNM-D12 | Tray menu keeps a status line | closed | CNM-D6 |
| CNM-D13 | Server errors give up after 8 retries | closed | CNM-D3 |
| CNM-D14 | No test writes to the owner's real profile | closed | - |
| CNM-D15 | Phase 5 scope, uninstall switch, author and icon | closed | CNM-D4, CNM-D5 |
| CNM-D16 | Who decides what | closed | CNM-D14 |
| CNM-D17 | Public pages use system fonts | closed | CNM-D16 |
| CNM-D18 | Brand, README, landing and license | closed | CNM-D15, CNM-D17 |
| CNM-Q4 | Wizard step 3 wording for the Testing path | closed | CNM-D7, CNM-D6 |

## Closed decisions

### CNM-D1: Core feature scope

- Decision: The core feature is both private upload that keeps the recording date and safe disk cleanup, with equal weight, built first. Decided by the owner, 2026-12-17.
- Why: the owner chose "both, equal" [user].
- Rejected: upload with the recording date as the only core - the owner chose both [user]. Disk cleanup as the only core - the owner chose both [user].

### CNM-D2: Google sign-in model

- Decision: Each user creates their own Google Cloud project and Desktop OAuth client, guided by an in-app wizard. Decided by the owner, 2026-12-17.
- Why: a shared OAuth client with the sensitive YouTube upload scope shows an "unverified app" warning, is capped at 100 users for its lifetime until Google verifies it, and shares one daily upload quota across all users [agent].
- Rejected: a bundled OAuth client with one-click sign-in - the owner chose the wizard [user]. Both, wizard by default plus an optional bundled client - the owner chose the wizard [user].

### CNM-D3: Local file handling after upload

- Decision: Move the local file to the Recycle Bin immediately once YouTube reports the video processed. Decided by the owner, 2026-12-17.
- Why: the owner chose "move to Recycle Bin immediately" [user]. The Recycle Bin, not a permanent delete, keeps a recovery path [agent].
- What breaks if ignored: a delete before processing succeeds loses the only copy when YouTube rejects or fails the video.
- Rejected: keep N days, then Recycle Bin - the owner chose immediately [user]. Clean only when the disk is nearly full - the owner chose immediately [user].

### CNM-D4: Tech stack

- Decision: Go + Wails v3 + `google.golang.org/api/youtube/v3` + `golang.org/x/oauth2`. Decided by the owner, 2026-12-17.
- Why: the upload, OAuth and YouTube API core has official Google Go libraries; the multi-step wizard fits a web UI; Wails v3 (stable 2026-10-26) has a built-in tray; the owner already ships Go projects [agent]. The Go client resumes after transient network errors but exposes no resume after a process restart, so the session URI must be persisted and resumed with the resumable upload protocol (about 150 lines of HTTP), proven in Phase 1 [agent].
- Rejected: Rust + egui - the owner chose Go [user]. C# .NET + WPF/WinUI - the owner chose Go [user]. Tauri v2 - the owner chose Go [user].

### CNM-D5: Product name and spelling

- Decision: Display name `Cinémoire`; repository, folder and binary name `Cinemoire` without the accent. Decided by the owner, 2026-12-17.
- Why: an accented character in a path or a GitHub repo name causes encoding problems [agent].
- Rejected: `Cinémoire` with the accent everywhere - the owner chose no accent for the repo [user]. Earlier name candidates (RecLift, RecWise, MomentReel, MemoryWise and others) - the owner chose Cinémoire [user].

### CNM-D6: Sketch approval before UI code

- Decision: The setup wizard, queue window and tray menu each get a plain-word description, a simple sketch and measurable acceptance criteria, and the owner approves the sketch before any code for that screen. Decided by the owner as a standing rule for all projects; recorded for this pack 2026-12-17.
- Why: text alone drifted as it was passed between several people on an earlier project [user].

### CNM-D7: Consent screen stays in Testing

- Decision: the test project (Cinemoire Test, on the owner's test account) stays in publishing status Testing, with the owner's own account as the only test user. In production is decided later, when the project has a landing page that can host a privacy page. Recorded 2026-12-18.
- Decided by: the assistant doing the setup, under the owner's delegation, and reported to the owner afterwards; the owner did not object. It is not an owner decision. The delegation, in the owner's words (verbatim): "Bạn làm hết cho tôi. Nhưng nhớ phải cap màn hình lại và lưu vào 1 folder trong repo (nhớ thêm vào git exclude thay vì git ignore). Đoạn nào cần tôi thì dừng lại và hỏi".
- Why: in the Google Cloud console the Publish app button stayed disabled ("complete your configuration on the Branding page") although app name, support email and contact email were set; the missing item was not found [agent]. Sign-in in Testing expires after 7 days [agent].
- Evidence: docs/baseline/cinemoire.roadmap.md, "Phase 1 results".
## Closed questions

### CNM-Q1: obs-websocket default

- Decision: off by default; folder watching with a file-closed check is the default finish signal; websocket stays an optional extra for later.
- Owner's words (verbatim): first "1. vì sao cần nó ? dùng để làm gì ?"; then the owner chose "Đồng ý, tắt mặc định" for the question "obs-websocket: tắt mặc định, để tùy chọn sau?".
- Explanation given to the owner: websocket only adds an exact "recording stopped" event and the output path, and costs a password and a setup step; folder watching already detects a finished recording.

### CNM-Q2: Failed or rejected YouTube processing

- Decision: keep the local file, mark the queue entry failed, notify the user, offer retry. Never move it to the Recycle Bin.
- Owner's words (verbatim): "2. approve"

### CNM-Q3: Title format

- Decision: if the file name already contains a parseable date and time, use the file name as the title unchanged and take the recording date from it; otherwise the title is `YYYY-MM-DD HH-mm - <file name>` (ASCII hyphen) with the file creation time as the date. Never prefix twice.
- Owner's words (verbatim): "3. tôi đang lo là bị duplicate datetime khi obs thường sẽ đặt tên file là datetime"
- Approval (owner's words, verbatim): "Đồng ý", for the question "Tiêu đề: nếu tên file đã có ngày giờ thì giữ nguyên, không thì thêm ngày giờ phía trước?".

### CNM-D8: obs-websocket integration is not in Phase 4

- Decision: Phase 4 has only the obs-websocket switch in Settings, off by default (CNM-Q1). The websocket connection itself comes later. Closed 2026-12-18.
- Owner's words (verbatim), question "Phần kết nối obs-websocket để sau, Phase 4 chỉ có công tắc tắt sẵn trong Settings?": "Đúng, để sau".

### CNM-D9: Start with Windows, on by default

- Decision: Settings has a "Start with Windows" checkbox, ticked by default. It uses the per-user Run key or a Startup shortcut, nothing that needs administrator rights, and is removed cleanly when unticked or on uninstall. Closed 2026-12-18.
- Owner's words (verbatim), question "App có tự khởi động cùng Windows không?": "Có, ô chọn trong Settings, bật sẵn".
- Note: the first proposal was off by default; the owner chose on [user].
- The per-user Run key or Startup shortcut detail is an implementation note, not the owner's words.
### CNM-D10: Sign-in step shows the YouTube channel title

- Decision: wizard step 5 shows the signed-in YouTube channel title (or "Signed in" when none), not the account email. No extra permission is requested. This changes the approved sketch, which showed "Signed in as name@example.com". Closed 2026-12-18.
- Owner's words (verbatim), question "Bước đăng nhập hiện gì?": "Tên kênh YouTube (như hiện tại, ít quyền hơn)".
- Why: showing the email needs one more permission; the app asks only for YouTube upload and read access [agent].
### CNM-D11: Settings window sketch

- Decision: the Settings window follows docs/sketches/settings-sketch.html (540 px wide, one row per setting, no Save button, changes apply at once). The five-row version, with the Bandwidth limit row repeated in Settings in addition to the tray menu (window 540 x 580), is approved. Recorded 2026-12-18.
- Owner's words (verbatim): "Duyệt" for the Settings sketch; "Lặp lại trong Settings" for the question whether the bandwidth limit is also shown in Settings.
- Owner's words (verbatim) on the updated five-row sketch: "Duyệt".
### CNM-D12: Tray menu keeps a status line

- Decision: the tray menu keeps a disabled status line at the top (for example "Cinémoire idle / 1 uploading"), as drawn in the tray sketch's menu picture. This amends the tray sketch's acceptance line "Menu entries: Open queue, Pause/Resume, Bandwidth limit, Settings, Set up again, Quit. Nothing else.": the status line is allowed in addition to those six entries. Closed 2026-12-18.
- Owner's words (verbatim), on the tray menu status line: "Giữ".

### CNM-D13: Server errors give up after 8 retries

- Decision: a lost network connection retries without limit (the sketch's toast says "Will retry automatically."), but an outage of server errors (HTTP 5xx or 429) still gives up after 8 retries and the job becomes Failed with Retry. Closed 2026-12-18.
- Owner's words (verbatim), question whether 5xx or 429 should also retry without limit: "Không, bỏ sau 8 lần".

### CNM-D14: No test writes to the owner's real profile

- Decision: automated tests write nothing to the owner's real profile. They use the in-memory credential store and fakes only. Tests that touch the real Windows Credential Manager or the real Recycle Bin live behind the build tag `realmachine` and run by hand only after a per-run yes from the owner, with backup and rollback. Any agent check that writes to Windows Credential Manager, HKCU registry keys, Windows settings, the clipboard, or makes real network calls needs the same per-run yes. Closed 2026-12-18.
- Owner's words (verbatim): "Không, chỉ kho trong bộ nhớ, kiểm kho Windows bằng tay khi có yes".
- The general rule (writes to the real profile need a per-run yes, with backup and rollback, even for a test) is a standing project rule, not a quote of the owner.
### CNM-D15: Phase 5 scope, uninstall switch, author and icon

- Decision: Phase 5 builds one standalone Windows exe (-trimpath, -H windowsgui, version stamped, icon and file details with product name Cinémoire), no code signing, no installer, no auto-update; a leak audit runs before any push. A command-line switch `cinemoire.exe -uninstall` asks once, then removes the Run and StartupApproved values, the notification keys (AppUserModelId\Cinemoire and the activator CLSID), the Credential Manager entries and the app data folder, and leaves the recordings and YouTube untouched. The author field stays a placeholder until the owner types the name. The icon is drawn from scratch from the brand dot and is approved by the owner before it goes into the build. Closed 2026-12-18.
- Owner's words (verbatim): Phase 5 description: "Đúng, làm tiếp"; the -uninstall switch: "Đồng ý"; author and icon: "Tôi sẽ gõ tên tác giả, cho vẽ icon".
- Icon: variant A, a deep-red ring and dot on a warm off-white tile (the app header mark). Owner's words (verbatim): "A Chấm trong vòng".
- Phase 5 plan approved, including the exact -uninstall confirmation. Owner's words (verbatim): "Đồng ý". The confirmation is a Windows message box with Yes and No, No the default. Title: "Uninstall Cinémoire". Text: "Remove Cinémoire from this PC? This removes the start with Windows entry, the notification registration, your Google sign-in saved by Cinémoire, and its settings and queue. Your recordings and your YouTube videos are not touched. You can delete Cinemoire.exe yourself afterwards." After Yes: "Cinémoire was removed." and the app exits; after No nothing changes; a running Cinémoire is stopped first.
- A real -uninstall run on the owner's machine needs its own per-run yes with backup and rollback (CNM-D14).
- Additions 2026-12-18. Owner's words (verbatim): commit email "Giữ nguyên" (keep the personal email in commits, no history rewrite); planning pack "Bỏ chữ [test account name], giữ pack công khai" (remove the test account name, keep the pack public; the name is redacted from this quote on purpose); -uninstall "Thêm cả hai" (also remove the WebView2 data folder and the notification image in the temp folder); tray attention badge colour #e03a4b "Chấp nhận"; git history "Push nguyên lịch sử" (push the history as it is, no rewrite; older commits still show the test account name and earlier workflow wording). This is not the go to push. Release target, owner's words (verbatim): author name "tên tôi: the-khiem7"; GitHub "Dùng gh cli tạo repo public"; repo and release "Cinemoire tạo bằng gh, tôi đồng ý". Repository: public, account the-khiem7, name Cinemoire (CNM-D5). The push, repo creation and release wait for the owner's final go. Final go, owner's words (verbatim): "Thêm README một đoạn trước rồi push" (one README paragraph first, then push).
### CNM-D16: Who decides what

- Decision: small, technical and reversible questions are decided without the owner: by the implementer when the pack already gives a direction (recorded here and mentioned in one line in the next report), otherwise by the project coordinator on a recommendation. The owner decides only big questions: anything public (push, release), deleting or rewriting data that cannot be recovered, money or accounts, real-machine writes under the per-run rule (CNM-D14), a UI sketch or design pick, and a change of scope or product direction. Big questions keep the write-back: what, steps, backup, rollback, exit criteria. Recorded 2026-12-18.
- Source: a standing rule from the owner, relayed by the project coordinator; not the owner's verbatim words.
### CNM-D17: Public pages use system fonts

- Decision: the README pictures and the landing page use the system font stack only, no web font, so a visitor's browser asks no font host. The landing keeps the wizard's line "about 5 minutes, once". Also decided by the project coordinator under CNM-D16: the tagline "Your screen recordings, kept private and dated." and a still README banner. The variant picks and the license are in CNM-D18. Decided 2026-12-18 under CNM-D16 (small, reversible; follows the no-telemetry rule and the wizard copy).
### CNM-D18: Brand, README, landing and license

- Decision: brand variant B (serif wordmark where the ring-and-dot mark stands in for the "o"; the app icon stays icon A), README variant B (one recording from start to finish: queue window picture and a timeline, still banner, the agreed tagline), landing page variant A (the animated journey from recording to private upload to Recycle Bin, one self-contained page for GitHub Pages, system fonts, nothing loaded from outside), license GNU AGPL-3.0 with the copyright holder the-khiem7. Sketches are kept locally, outside the repository. Pushing, enabling GitHub Pages and updating the release wait for the owner's go. Recorded 2026-12-18.
- README rule (owner taste, verbatim, said about another project and applied here): "cái readme chưa dùng nhiều visuall lắm. Tôi không thích kiểu liệt kê text box như thế, tất cả banner trong readme phải là mình minh họa". Every banner and section header in the README is our own illustration; lists and text boxes are drawn as pictures, commands stay copyable code.
- README and landing direction (round 2): one large drawn scene per section beside short text, with the thread-and-objects timeline row for One recording and Known limits. Owner's words (verbatim): "B Mỗi phần một cảnh, kèm dòng thời gian của A".
- Publishing go, owner's words (verbatim): "Cho cả ba, push nguyên 14 commit" (push the 14 local commits as they are, enable GitHub Pages from main /docs, add the license line to the v0.1.0 release notes). Done 2026-12-18.
- Owner's words (verbatim): brand "B Vòng tròn thay chữ o"; README "B Một bản ghi từ đầu đến cuối"; landing "A Hành trình có hoạt ảnh"; license "AGPL".
### CNM-Q4: Wizard step 3 wording for the Testing path

- Decision: the wizard offers the Testing path in step 3 with the 7-day warning, next to "In production". Closed 2026-12-18.
- Owner's words (verbatim), question "Wizard có đường Testing (cảnh báo phải đăng nhập lại sau 7 ngày) không?": "Có, vì In production chưa làm được".
- Context: the approved wizard sketch (docs/sketches/ui-sketches.html, step 3) says "In production"; on the owner's test project Publish stayed disabled (CNM-D7). The Testing wording to show: if Google does not allow publishing, stay in "Testing", add your own account as a test user, and know that sign-in then expires every 7 days; the app shows "signed out, sign in again" instead of failing.

### CNM-D3 clarification (2026-12-18)

- Owner's words (verbatim), question "Chữ ngay trong yêu cầu xóa file: nghĩa là xóa vào Recycle Bin ngay sau khi YouTube báo xử lý xong?": "Đúng".

## Open questions

None.