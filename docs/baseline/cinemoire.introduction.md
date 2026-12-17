---
baseline_schema: "3.1.0"
pack: "cinemoire"
document: "introduction"
status: "active"
updated: "2026-12-17"
code_ref: "unknown"
---

# Cinemoire - Introduction

Display name: **Cinémoire**. Repository, folder and binary name: `Cinemoire` (no accent), decided in CNM-D5 in `cinemoire.hallucination.md`.

## Pain points

- Screen recording software writes video files continuously, so the disk fills up over time.
- Recordings worth keeping must be uploaded to YouTube by hand before the local file can be deleted. This is easy to forget, so it only happens once the disk is already full.
- By then many recordings are old, but YouTube shows only the upload date, so an old recording looks new.

## Problem

There is no light background app that does the whole chain: notice a finished recording, upload it to YouTube as private, keep the real recording date visible, and free the disk safely.

## Example situation

The owner stops a recording at 14:03. A few minutes later Cinémoire uploads it as private with the title `2026-12-18 14-03 · <file name>` and the recording date set on the video. When YouTube reports the video processed, Cinémoire moves the local file to the Recycle Bin. The disk never fills, and the title in YouTube Studio shows when each video was recorded.

## Core feature (selling point)

Two parts with equal weight, both built first (CNM-D1):

1. **Private upload that keeps the recording date.** Every upload sets `privacyStatus = private` explicitly, writes the recording date to `recordingDetails.recordingDate` and to the title, and resumes from where it stopped after a network drop or an app or machine restart.
2. **Safe disk cleanup.** The local file moves to the Recycle Bin immediately once YouTube reports the video processed (CNM-D3). Never a permanent delete, never before processing succeeds.

Simplest setup the core must work on: one recording folder, default recording settings, no obs-websocket, one Google account.

## Secondary features

- Folder watching plus a "file is finished" check (file closed, remux finished when remux is enabled).
- Optional obs-websocket v5 `RecordStateChanged` event as an extra finish signal, only when the user enables it.
- Tray icon: queue view, pause, bandwidth limit, error notifications.
- First-run setup wizard for the user's own Google Cloud project and OAuth client (CNM-D2).

## Current truth

- No code exists. The repository holds only this pack. Everything below `Target` is planned.

## Target

A single Windows executable that runs in the tray, idles light (target measured in Phase 1), and needs no terminal. Built with Go, Wails v3 and the official Google Go client libraries (CNM-D4).

## Constraints

- Uploads are always private. YouTube defaults to public when `privacyStatus` is omitted (YouTube Data API revision history, 2026-11-02), so the field is always set.
- Each user creates their own Google Cloud project, enables YouTube Data API v3 and creates a Desktop OAuth client. Default quota is free and allows about 100 `videos.insert` calls per day per project.
- The OAuth consent screen must be "In production"; in "Testing" refresh tokens expire after 7 days, which would sign a background app out. The wizard tells the user this.
- Videos longer than 15 minutes need a phone-verified YouTube account. The wizard tells the user this.
- Refresh tokens are stored in Windows Credential Manager, never in plain files or logs.
- Public project material (repo, docs, README, brand, commits) names no other product as a source of the idea.
- Every screen with a visual interaction (setup wizard, queue window, tray menu) needs a sketch the owner approves before any code for it (CNM-D6).
- Brand, README and landing page are the orchestrator's work, not part of this pack's initial scope.
