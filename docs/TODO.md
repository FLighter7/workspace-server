# TODO

Open work, and what is left to check. Remove an item when it is done; add what you leave undone or unverified. How things work and why: [architecture.md](architecture.md).

## The files plan

- **A divergence does not end by itself** when both servers come to hold the same set while it waits (a device that syncs with both writing the same merge to each): a device still has to choose, and nothing is then written. Comparing the two sets while waiting would need the app's session to the main kept open; left out for now.
- **The subordinate's devices are not told of a choice made on the main** until it reaches the subordinate: while the two are apart, they keep showing the question, and a choice they make there wins.
- **Puts on an HDD are slower than the channel:** 26–28 MiB/s against about 48 (the files plan's stage 2, `tmp/reports/files-stage2/memory.md`); what is left is the disk's own cost of the fsync of the complete body (about 2.7 s per 256 MiB on the test HDD) and of the progress records (at most every 5 s). Possible optimizations, from stage 0 (`tmp/reports/files-stage0/`): a writer goroutine with a queue for large bodies (full speed for memory), and a larger SCTP receive buffer (`SetSCTPMaxReceiveBufferSize` 4 MiB: pion/sctp 1.12.0 is slow to leave a full receive window after the message handler pauses).

## Waiting for the user

- **Release `@flighter/wss-client` 1.0.0 once a release candidate is checked,** by hand ([architecture.md](architecture.md#packaging-ci-release), "Publishing the package"; the user's decision, 2026-11-13). Done: `1.0.0-rc.1` (2026-11-13), `1.0.0-rc.2` (2026-11-14) and `1.0.0-rc.3` (2026-12-03, the family plan) are on npm with their tags, and todo depends on exactly `1.0.0-rc.3` (2026-12-03, its CI checking the server out at `v1.0.0-rc.3`). In this order:
  - push todo, and see its CI pass on GitHub's runner, its server e2e tests included, and GitHub Pages serve the new build; the installed servers are updated with it, since a device on `1.0.0-rc.2` learns no fallback servers from a server of the family plan;
  - the user checks the release candidate by hand (below). A bug found meanwhile goes out the same way, as the next candidate;
  - publish `1.0.0` from `client/` without `--tag next` (`pnpm publish --access public`), which moves `latest` to it; tag the server `v1.0.0` (C6), and todo moves to `^1.0.0`.

## Checks on real machines

Everything about the local hub (a subordinate, handing it out, switching the main) has run on one Windows machine only, every server on `127.0.0.1`. The steps, with pass/fail criteria and a results table, are in `tmp/reports/2026-11-12-hub-manual-steps.md` (gitignored, on the user's machine). Verdicts go into [architecture.md](architecture.md#what-has-been-verified-where), "What has been verified, where".

- **The network away from home** ([architecture.md](architecture.md#away-from-home-the-network-not-checked-yet)): the Mac with no network at all, in Safari and in Chrome, with and without a `127.0.0.1` host in the code; a phone on its own hotspot finding the laptop by its `.local` name, iPhone and Android. The results decide whether a `127.0.0.1` host gets built.
- **The Mac as the laptop:** a foreign network, sleep and wake, the PC's server restarting.
- **Linking on two machines:** the laptop linked to the PC by a pasted code and by a real camera; "Pair this computer's browser" in Safari and in Chrome; the camera's `BarcodeDetector` path (Chrome on macOS uses it instead of qr-scanner's worker, untested anywhere).
- **Switching the main on two machines:** a planned switch from each page; a forced one with the PC off, then the PC back on and stepping down by itself; removing a PC gone for good on the laptop's Devices.
- **Phones through the laptop:** iPhone and Android on the laptop's server through a hotspot; a phone paired with the PC syncing through the laptop while the PC is off, and following the laptop after a switch. These need a todo with fallback servers on the phone: the deployed one once todo's move to `1.0.0-rc.1` is pushed and deployed, or a local build behind an HTTPS tunnel.
- **Clients never tried at all:** Mac Safari and Android (the hub checks above cover both).
- **todo's screen reader run** (`pnpm run test:sr`, Windows, the machine left alone), not run since the Sync page gained the "Through {name}…" line, the `notMain` reason, and "Server: {name}" after the device follows a new main. No NVDA scenario covers those lines yet: the run catches regressions, and the new lines need a scenario or a listen by hand.
- **The diagram** (`docs/images/connections*.svg`) was rendered and checked only on Windows (Chromium and WebKit, with glyphs 7% wider standing in for Mac fonts): look at it on GitHub, light and dark theme, and in Safari on the Mac.
- **Replacing a document under a reader where POSIX renames are missing:** on FAT, exFAT, an SMB share or Windows before 10 1809, `fsutil.Rename` falls back to `os.Rename` on `ERROR_INVALID_PARAMETER`, `ERROR_NOT_SUPPORTED` or `ERROR_INVALID_FUNCTION`, the errors the documentation and Go's own fallbacks lead one to expect; none was observed. Check on a FAT or exFAT volume (a VHD will do) that the fallback is taken and that a commit over an open reader then fails as "busy" rather than corrupting anything.
- **A commit cut short by a real crash or power loss:** the store's recovery (the journal applied again at the next operation or start) is tested by making each file operation fail in turn, not by killing the process or the power; nor has a long transaction resumed across a real restart of an installed server.
- **"Open folder" on the Apps tab:** `autostart.OpenFolder` called from a console process on Windows 10 (2026-11-14) opened an Explorer window at exactly that folder (checked through `Shell.Application.Windows()`). Still unchecked: from a server started at login (no console), whether it comes in front of the browser or opens behind it (a background process may not take the foreground; the guide warns that it may open behind); and in Finder on the Mac.
- **The folder window on the Mac** (Server → Server folder → Browse…): `osascript`'s `choose folder` from a server started at login, in front of the browser, and Cancel; and on Windows, Browse… pressed in a browser by a person (checked through requests only, 2026-12-03).
- **One folder per server** (2026-12-28): everything ran on one Windows machine, with throwaway servers in `tmp/`. Still unchecked:
  - **moving to a second computer** with a paired phone: stop the server, copy `WSSData`, choose the copy there, and see the phone find it by its `.local` name and sync with no new code;
  - **the switch "Start at login"** (2026-12-29, D19), run so far with stand-ins for the system's part only. On Windows: turned on, the task holds the program file and the folder; turned off and on in a server that the task started, the server runs on; after a stop the task is still there and starts the server; the file opened by hand opens the entry's folder. On macOS, the same with the LaunchAgent, and that the server stays loaded after the switch is turned off;
  - **the real autostart** (it changes the user's login items). On Windows, checked with the task run on demand (2026-12-29, [architecture.md](architecture.md#what-has-been-verified-where)); left: a real logon after the folder was changed on the page, and a folder on a disk that is connected only after the logon. On macOS, all of it: `start` with a folder and without one, a change of the folder on the page while the server runs, that launchd takes the rewritten plist at the next login, and that a crashed server restarts on the new folder (`LoginDir`). On Linux, the same with systemd;
  - **a disk pulled out** while its server is open, and connected again.
- **Older, unchecked:** the mDNS responder on a Windows machine with several adapters; whether a device connects right after "Allow" in the Windows Firewall dialog of a first start.

## Known gaps

- **The device registry travels in one frame** of at most 256 KiB: about 700 devices with a full list of 1,000 removals. A family near that size needs the registry split over several frames.
- **A server removed on one side during a split** cannot be told by the other (L29); two mains then stay mains until the user unlinks or links one by hand.
- **A promoted main dials the servers it waits for** up to every 5 minutes until each has followed it once (L30), a laptop asleep included.
- **On a subordinate, deleting an app lists "To be disconnected: <devices>" for both buttons** (`DeleteAppDialog`), which is true of "Delete everywhere" only: with "Only on this server" the devices keep syncing through the family's other servers, and only this one stops serving the app.
- **An `apps` answer can arrive after a newer `apps` push** on a link session, so a subordinate may sync an older app list until the next change or reconnect. Rare; answering under the same lock as the pushes, as the registry does, would close it.
- **The Upstream server row on a promoted main is wordy** (Server → Settings): tighten its text.
- **Older servers** (moot until releases differ, since none of these versions was released): a subordinate from before the switch of the main would halt on `takeOver`, and a server from before the family plan (2026-12-03) does not link with a newer one, since `announce` and `apps` now carry the registry and the app list.
- **Older layouts are not read** (nothing migrates, D12). A server from before 2026-12-28 kept its settings beside the data's folder, `WSS-Data`: by hand, with the server stopped, rename that to `WSSData` and move the `*.json` files and `server.log` into `WSSData/settings/`. Data from before 2026-11-13, in `apps/` straight in the chosen folder, goes into `WSSData/apps/`.
- **The main's Apps tab drops a divergence's mark once a device of the main chose,** while the choice still waits to reach the subordinate (`Hub.Divergences` lists only those waiting for a choice); the subordinate's page keeps the mark until the choice arrives there.
- **An installed server updated past 2026-11-13** keeps an old `history/` folder in each app's folder, unused (delete it by hand), and logs `history` and `maxBytes` in `apps.json` as unknown keys, giving each app the default quota.
- **Docker:** an image for a NAS is a later step; it needs host networking for UDP and mDNS.
- **`TestForcedSwitchThenTheMainsMeet` (`internal/upstream`) is flaky on macOS with `-race`** (seen 2026-12-02): run alone with `-count=3` it failed twice at `switch_test.go:184`, "timed out waiting for the tablet to hold the laptop's write" (the tablet saw a divergence from the laptop instead), while the whole package passed on a rerun. Not looked into.
