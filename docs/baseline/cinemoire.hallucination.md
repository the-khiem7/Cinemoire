---
baseline_schema: "3.1.0"
pack: "cinemoire"
document: "hallucination"
status: "active"
updated: "2026-12-17"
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
| CNM-Q1 | obs-websocket default | open | CNM-D2 |
| CNM-Q2 | Failed or rejected YouTube processing | open | CNM-D3 |
| CNM-Q3 | Title format | open | CNM-D1 |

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
- Why: text alone drifted between owner, analyst, orchestrator and workers on an earlier project [user].

## Open questions

### CNM-Q1: obs-websocket default

Should the optional obs-websocket `RecordStateChanged` signal be off by default, with folder watching as the only default finish signal?

- Recommendation: off by default. Folder watching with a file-closed check works on the simplest setup and needs no password; the wizard offers websocket as an extra step.

### CNM-Q2: Failed or rejected YouTube processing

What happens to the local file when YouTube processing fails or the upload is rejected?

- Recommendation: keep the local file, mark the queue entry failed, notify the user, and offer retry. Never move it to the Recycle Bin.

### CNM-Q3: Title format

Is `YYYY-MM-DD HH-mm · <file name>` the title format, with the recording date taken from the file creation time?

- Recommendation: yes, with the file creation time as the source and the OBS default file name pattern parsed first when it holds a date.
