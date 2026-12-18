<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.webp"><img src="docs/assets/banner.webp" width="830" alt="Cinémoire. Your screen recordings, kept private and dated. The wordmark is set in a serif with its letter o drawn as the deep-red ring and dot of the app icon, beside a monitor showing a recording, a private video card with a lock, and a Recycle Bin."></picture></p>

Cinémoire is a small Windows tray app. It uploads your finished screen recordings to your own YouTube channel as private videos, keeps the recording date in the title and the video details, and moves the local file to the Recycle Bin once YouTube has processed it.

I made it because OBS keeps filling my disk, and I only upload the recordings worth keeping when the disk is already full. By then YouTube shows only the upload date, so an old recording looks new.

[One recording](#one-recording-start-to-finish) · [Install](#install) · [First run](#first-run) · [Known limits](#known-limits) · [Uninstall](#uninstall) · [Build from source](#build-from-source)

<h2 id="one-recording-start-to-finish"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-recording-dark.webp"><img src="docs/assets/s-recording.webp" width="830" alt="One recording, start to finish: a thread with five ring nodes. You stop recording on a monitor, the file is closed, it uploads as a private video with a dated title, YouTube processes it, and the file goes to the Recycle Bin."></picture></h2>

Every upload is private, and the recording date goes into the title and into the video's recording details. If the file name already holds a date and time, it stays the title unchanged. Otherwise the title is `YYYY-MM-DD HH-mm - file name`. An upload resumes after a network drop or after the app or Windows restarts. The local file moves to the Recycle Bin, never a permanent delete, and only after YouTube reports the video processed. If processing fails, the file stays and the queue offers Retry.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/queue-dark.webp">
  <img src="docs/assets/queue.webp" alt="The Cinémoire queue window. Five rows, each titled with the recording date: one uploading at 62 percent with a Pause button, one processing, one done and moved to the Recycle Bin with an Open on YouTube button, one failed with the local file kept and a Retry button, and one queued, waiting for the file to finish. A Pause all button sits at the bottom." width="830">
</picture>

<h2 id="install"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-install-dark.webp"><img src="docs/assets/s-install.webp" align="right" width="420" alt="Install: a downloaded Cinemoire.exe next to its sha256 check, then the app icon in the Windows tray."></picture></h2>

Cinémoire runs on Windows 10 or 11 with WebView2 (built into Windows 11). Download `Cinemoire.exe` and `Cinemoire.exe.sha256` from the [latest release](https://github.com/the-khiem7/Cinemoire/releases/latest), check the hash, and run it. There is no installer. The app lives in the tray, and it starts with Windows unless you untick that in Settings.

<br clear="all">

To check the download, run this in PowerShell in the folder you saved it to. The hash it prints must appear in the `.sha256` file.

```powershell
(Get-FileHash .\Cinemoire.exe -Algorithm SHA256).Hash.ToLower()
Get-Content .\Cinemoire.exe.sha256
```

<h2 id="first-run"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-first-run-dark.webp"><img src="docs/assets/s-first-run.webp" align="left" width="420" alt="First run: six small setup windows climbing like steps, numbered one to six, with the ring and dot hopping from the first to the last."></picture></h2>

The setup wizard opens on first run. It takes about 5 minutes, once, in your own Google Cloud project: welcome, create a project and enable YouTube Data API v3, set the consent screen, add your Desktop OAuth client, sign in with Google (the sign-in is kept in Windows Credential Manager), and pick the folder where OBS saves recordings.

After that, left click the tray icon for the queue. The tray menu has Pause or Resume, a bandwidth limit, Settings, setting up Google again, and Quit.

<br clear="all">

<h2 id="known-limits"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-limits-dark.webp"><img src="docs/assets/s-limits.webp" width="830" alt="Known limits: a thread with six signposts. 7 days: sign-in in Testing. 15 minutes: longer videos need a phone-verified channel. Not verified: Google warns about the app. Not code signed. Daily quota. Retries."></picture></h2>

While the consent screen is in Testing, Google signs you out every 7 days, and Cinémoire shows "signed out" and asks you to sign in again. Videos over 15 minutes need a phone-verified YouTube channel (youtube.com/verify). Google warns that the app is not verified, because it runs on your own Google project; choose Advanced, then Continue. `Cinemoire.exe` is not code signed, so Windows warns on the first run. A daily upload quota applies to your Google project. A lost network retries without limit. Server errors (HTTP 5xx or 429) give up after 8 retries, and the item shows Failed with Retry.

<h2 id="uninstall"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-uninstall-dark.webp"><img src="docs/assets/s-uninstall.webp" align="right" width="420" alt="Uninstall: a confirmation window with No as the default button, the app icon lifting out of the Windows tray, and the folder of recordings and the videos left in place."></picture></h2>

Uninstall asks once. It then removes the start with Windows entry, the notification registration, your Google sign-in saved by Cinémoire, and its settings and queue. Your recordings and your YouTube videos are not touched. Delete `Cinemoire.exe` yourself afterwards.

<br clear="all">

```powershell
.\Cinemoire.exe -uninstall
```

<h2 id="build-from-source"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-build-dark.webp"><img src="docs/assets/s-build.webp" align="left" width="420" alt="Build from source: a terminal window with a progress bar, an arrow, and the finished Cinemoire.exe with its hash."></picture></h2>

You need Windows and Go (the version in `go.mod`). The build writes `dist/Cinemoire.exe` and prints its size and SHA-256. The app is built with Go and Wails v3.

<br clear="all">

```powershell
pwsh scripts/build.ps1
```

<h2 id="license"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/s-license-dark.webp"><img src="docs/assets/s-license.webp" align="right" width="420" alt="License: a document headed GNU AGPL-3.0, stamped with the ring and dot mark."></picture></h2>

Copyright (C) 2026 the-khiem7

Licensed under the GNU AGPL-3.0. See [LICENSE](LICENSE).

Made by [the-khiem7](https://github.com/the-khiem7).

<br clear="all">
