<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.webp">
    <img src="docs/assets/banner.webp" alt="Cinémoire. Your screen recordings, kept private and dated. The wordmark is set in a serif, and its letter o is a deep-red ring with a dot, the same mark as the app icon." width="830">
  </picture>
</p>

Cinémoire is a small Windows tray app. It uploads your finished screen recordings to your own YouTube channel as private videos, keeps the recording date in the title and the video details, and moves the local file to the Recycle Bin once YouTube has processed it.

I made it because OBS keeps filling my disk, and I only upload the recordings worth keeping when the disk is already full. By then YouTube shows only the upload date, so an old recording looks new.

[Download](#install) · [One recording](#one-recording-start-to-finish) · [First run](#first-run) · [Known limits](#known-limits) · [Uninstall](#uninstall) · [Build from source](#build-from-source)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/queue-dark.webp">
  <img src="docs/assets/queue.webp" alt="The Cinémoire queue window. Five rows, each titled with the recording date: one uploading at 62 percent with a Pause button, one processing, one done and moved to the Recycle Bin with an Open on YouTube button, one failed with the local file kept and a Retry button, and one queued, waiting for the file to finish. A Pause all button sits at the bottom." width="830">
</picture>

## One recording, start to finish

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/timeline-dark.webp">
  <img src="docs/assets/timeline.webp" alt="A five step timeline of one example recording: you stop recording and Cinémoire waits until the file is closed; it uploads the video as private with the title 2026-12-18 14-03 - Session; it resumes after a network drop or a restart; YouTube processes the video; the local file goes to the Recycle Bin, only after YouTube reports it processed." width="830">
</picture>

- Uploads are always private. The privacy field is set on every upload.
- The recording date goes into the title and into the video's recording details. If the file name already holds a date and time, it stays the title unchanged. Otherwise the title is `YYYY-MM-DD HH-mm - file name`.
- An upload resumes from where it stopped after a network drop or after the app or Windows restarts.
- The local file moves to the Recycle Bin, never a permanent delete, and only after YouTube reports the video processed. If processing fails, the file stays and the queue offers Retry.

The steps and titles above are an example. How long each step takes depends on your recording and your connection.

## Install

Cinémoire runs on Windows 10 or 11 with WebView2 (built into Windows 11).

1. Download `Cinemoire.exe` and `Cinemoire.exe.sha256` from the [latest release](https://github.com/the-khiem7/Cinemoire/releases/latest).
2. Check the download. In PowerShell, in the folder you saved it to, run:

   ```powershell
   (Get-FileHash .\Cinemoire.exe -Algorithm SHA256).Hash.ToLower()
   Get-Content .\Cinemoire.exe.sha256
   ```

   The hash printed by the first command must appear in the second output.
3. Run `Cinemoire.exe`. There is no installer. The app lives in the tray, and it starts with Windows unless you untick that in Settings.

## First run

The setup wizard opens on first run. It takes about 5 minutes, once. You use your own Google Cloud project, so the upload quota is yours.

1. Welcome.
2. Create a Google project and enable YouTube Data API v3.
3. Set the consent screen. Choose "In production", or stay in "Testing" if Google does not allow publishing (see the limits below).
4. Add your client: create a Desktop OAuth client and paste its JSON.
5. Sign in with Google. The sign-in is kept in Windows Credential Manager.
6. Pick the folder where OBS saves recordings.

After that, left click the tray icon for the queue. The tray menu has Pause or Resume, a bandwidth limit, Settings, setting up Google again, and Quit.

## Known limits

- **Sign-in lasts 7 days while the consent screen is in Testing.** Google signs you out every 7 days. Cinémoire then shows "signed out" and asks you to sign in again.
- **Videos over 15 minutes need a phone-verified YouTube channel.** You can verify at youtube.com/verify.
- **Google warns that the app is not verified.** It runs on your own Google project. Choose Advanced, then Continue.
- **Cinemoire.exe is not code signed.** Windows SmartScreen warns on the first run.
- **A daily upload quota applies to your Google project.** It is about 100 uploads a day by default.
- **Lost network retries without limit. Server errors (HTTP 5xx or 429) give up after 8 retries** and the item shows Failed with Retry.

## Uninstall

Run `Cinemoire.exe -uninstall`. It asks once, then removes the start with Windows entry, the notification registration, your Google sign-in saved by Cinémoire, and its settings and queue. Your recordings and your YouTube videos are not touched. Delete `Cinemoire.exe` yourself afterwards.

## Build from source

You need Windows and Go (the version in `go.mod`). From the repository root, in PowerShell:

```powershell
pwsh scripts/build.ps1
```

This writes `dist/Cinemoire.exe` and prints its size and SHA-256. The app is built with Go and Wails v3.

## License

Copyright (C) 2026 the-khiem7

Licensed under the GNU AGPL-3.0. See [LICENSE](LICENSE).

Made by [the-khiem7](https://github.com/the-khiem7).