---
baseline_schema: "3.1.0"
pack: "cinemoire"
document: "roadmap"
status: "active"
updated: "2026-12-17"
code_ref: "unknown"
---

# Cinemoire - Roadmap

## Status

| Phase | Scope | Depends on | Status |
|---|---|---|---|
| Phase 1 | Spike: restart-safe upload, idle RAM | - | done |
| Phase 2 | Core: watch, queue, private upload with date, Recycle Bin | Phase 1 | done |
| Phase 3 | Setup wizard (GCP project, OAuth) | Phase 2, sketch approved | done |
| Phase 4 | Tray, settings, notifications | Phase 2, sketch approved | done |
| Phase 5 | Packaging, single exe | Phase 3, Phase 4 | done |

## Phase 1: Spike

Prove the two technical risks behind CNM-D4 (tech stack) in `cinemoire.hallucination.md`.

- Upload a multi-GB test file as private with the resumable protocol, kill the process mid-upload, restart, and resume from the persisted session URI.
- Measure idle RAM of a Wails v3 tray app with the window closed and the WebView released.

Acceptance:
- A killed upload resumes and finishes without re-sending already-acknowledged bytes; the resulting video is private.
- Idle RAM is measured and recorded here, with the window closed.

Verification gate: a real upload to a test YouTube channel, not a build or a mock.

## Phase 2: Core

The core feature, CNM-D1 (core scope), on the simplest setup: one folder, no obs-websocket.

- Watch the recording folder; queue a file only after it is closed and, when remux is enabled, after the remuxed file is finished.
- Upload with `privacyStatus = private` always set, `recordingDetails.recordingDate`, and the dated title (CNM-Q3, closed).
- Persist the queue and session URIs so a restart resumes.
- Poll processing status; move the file to the Recycle Bin once processed (CNM-D3).

Acceptance:
- A recording stopped in OBS is uploaded private with the correct recording date in the title and `recordingDate`.
- The local file is in the Recycle Bin after processing succeeds, and never before.
- A failed processing keeps the local file (pending CNM-Q2).

Verification gate: an end-to-end run with a real OBS recording.

## Phase 3: Setup wizard

Wizard sketch approved by the owner 2026-12-18; owner confirmed the Phase 3 description 2026-12-18 with "Đúng, làm tiếp" (docs/sketches/ui-sketches.html); unblocked.

- Steps open the right Google Cloud console pages, take the pasted client JSON, sign in, and store the refresh token in Windows Credential Manager.
- Warn about "In production" consent status (7-day token expiry in Testing) and phone verification for videos over 15 minutes.
- Step 3 offers both outcomes, "In production" and Testing with the 7-day warning (CNM-Q4, closed, owner approved).

Acceptance: a new user reaches a working sign-in from a fresh machine by following the wizard alone.

## Phase 4: Tray and settings

Queue window and tray menu sketches approved by the owner 2026-12-18; unblocked. The owner confirmed the Phase 4 description 2026-12-18 with "Đúng, làm tiếp". obs-websocket connection is later (CNM-D8); Settings also has a "Start with Windows" checkbox, on by default (CNM-D9). The engine still needs: bandwidth limit, distinct signed-out and daily-quota states, progress with speed, pause at the next chunk.

- Tray menu: queue, pause/resume, bandwidth limit, open settings, quit. Error notifications.
- Settings: recording folder, optional obs-websocket (default pending CNM-Q1).

## Phase 5: Packaging

- One Windows executable, no installer prerequisite beyond WebView2.
- The owner confirmed the Phase 5 description 2026-12-18 with "Đúng, làm tiếp" (CNM-D15): -uninstall switch, author placeholder, icon approved before the build.

### Phase 1 results (2026-12-18)

- Resume: killed upload resumes the same session with 0 bytes re-sent (local fake server, 200 MB, 4 kill scenarios).
- Real-channel gate (test channel, project in Testing mode, 2026-12-17): a 4 s clip uploaded as private, was reported processed, kept its dated title once (the file name already carried the date) and was deleted afterwards. A 3 GB random file killed at about 25 percent resumed from the saved offset (no restart from zero) and finished, about 4 MB/s on this link; YouTube then stopped processing it as expected (random bytes), and the video never appeared in the API listing while Studio showed it as failed. The channel is empty again.
- Finding: the processing poll treats a missing video as a transient error and keeps polling until its limit. A video that YouTube drops needs to become Failed after a few consecutive not-found answers.
- Finding: recordingDate returned by the API shows the day only (time 00:00); the recording time lives in the title.
- Limits to document: the OAuth consent screen cannot be published without a public privacy page, so a project stays in Testing and sign-in expires after 7 days; videos over 15 minutes need a phone-verified channel; the sign-in screen warns about an unverified app.
- Idle RAM, Wails v3.1.0, Go 1.26.1, exe 12.0 MB: window never opened, main process 3.6 MB private working set, 48.6 MB commit, no WebView2 child. After open then close: 5.4 MB private working set, 51.1 MB commit, no WebView2 child. Window open: 6 children, 69 MB private working set.
- Wails needs DisableQuitOnLastWindowClosed; closing destroys the window and releases the WebView.
- Not verified: a real tray-menu click.

## Risks

- Restart-safe resume is not provided by the Go client library and must be built (Phase 1).
- Users leaving the OAuth consent screen in Testing get signed out after 7 days.
- A daily upload quota applies per Google project; the exact number of uploads it allows was not verified.

## Next action

- Released 0.1.0: https://github.com/the-khiem7/Cinemoire/releases/tag/v0.1.0 (tag v0.1.0 on 07484b7; Cinemoire.exe SHA-256 0ec3de91c12b5a3f131bc170f5bb01a73bea79a056073360621af33c7aed2f71).
- Real -uninstall run done 2026-12-18 on the release exe: approved text shown, Yes removed the Run and StartupApproved values, notification keys, credentials, app data and WebView2 folder; nothing else changed. Title bar shows icon A; the tray icon could not be reached by automation and is unchecked. Every exe path registers its own notification activator key, so test builds leave keys that one uninstall cannot see; three such leftovers were removed by hand.
- Published 2026-12-18: README and brand on https://github.com/the-khiem7/Cinemoire, landing page on https://the-khiem7.github.io/Cinemoire/ (GitHub Pages from main /docs), license line added to the v0.1.0 release notes.
- Tray checked 2026-12-18 on the release exe: icon A shows in the tray (in the hidden-icons area by default), and the right-click menu has the status line and exactly Open queue, Pause uploads, Bandwidth limit, Settings, Set up Google again, Quit, as sketched (CNM-D12).
- Found and fixed (not yet in a release): each start also registers the toast library's fixed callback key HKCU\Software\Classes\CLSID\{0F82E845-CB89-4039-BDBF-67CA33254C76}, which -uninstall did not remove; it now removes it only when it points to Cinemoire.exe, since other apps may share that ID.
- Released 0.1.1 on 2026-12-18 with this fix: https://github.com/the-khiem7/Cinemoire/releases/tag/v0.1.1 (Cinemoire.exe SHA-256 aebe72197a39be2189a48e30af11968f91c55ff5730b236416f11abe0987b0c6). Owner's words for the go (verbatim): "Cho cả ba".
- Real -uninstall rerun with 0.1.1: the callback key, notification registration, Run and StartupApproved values, credentials, app data and WebView2 folder are all removed; the CLSID list is identical to the one before the run.
