# workspace-server: user guide

[Русская версия](guide.ru.md)

## What it is

`workspace-server` is a small program you run on your own computer. It keeps each app's data as plain files in a folder on your disk, and it is the meeting point through which that app's devices (your phone, your laptop) sync with each other.

- **It knows nothing about the apps' data.** It stores what an app sends, in whatever format the app chose, and tells versions apart by their hash. There is no database and no schema.
- **It works over your local network.** Devices connect to it over WebRTC. After a one-time pairing, a device connects by itself whenever its app is open.
- **It needs no outside services.** There is no domain, no certificate to install, no account and no internet connection involved.

The first app that uses it is the todo app.

## Why it exists

A web app keeps its data in the browser, and the browser does not promise to keep it:

- clearing site data deletes it;
- the browser may evict it when space runs low;
- Safari deletes it after seven days without a visit.

`workspace-server` keeps a copy on your own disk, as a plain file you can read, back up and edit. It also carries changes between your devices, so the phone and the laptop see the same data.

## What it is not

- **Not the source of truth.** Each app keeps its own copy and treats the server as one more participant: the one with a disk that is always on. An app keeps working when the computer is off or the phone is away from home, and it catches up later.
- **Not a merge tool.** When two devices change the same data, the apps resolve it themselves. The server only refuses a write based on an out-of-date version.
- **Not reachable from outside your network,** and it has no user accounts. It is for one person's devices on one local network.

## What you need

- A computer that stays on while you want to sync: macOS, Windows or Linux. The server has **never been tested on Linux**; see [Known limits](#known-limits).
- Your devices on the **same local network** as that computer.
- An app that supports it, such as the todo app.

## Installing

Download the file for your system from [GitHub Releases](https://github.com/FLighter7/workspace-server/releases):

| System | File |
| --- | --- |
| macOS, Apple silicon | `wss-mac-arm64` |
| macOS, Intel | `wss-mac-amd64` |
| Windows | `wss-windows-amd64.exe` |
| Linux, x86-64 | `wss-linux-amd64` |
| Linux, ARM64 | `wss-linux-arm64` |

`SHA256SUMS` in the same release lists the checksums. The program is one file. There is no installer, and nothing else to install.

1. **Pick a permanent folder** for the file, not Downloads. The autostart (below) remembers where the file is.
2. **Rename the file** to `workspace-server`, or to `workspace-server.exe` on Windows. This guide uses that name.
3. **On macOS and Linux, make it executable.** In a terminal, in that folder (use the name of the file you downloaded):

   ```
   mv wss-mac-arm64 workspace-server
   chmod +x workspace-server
   ```

### The first run

The file is not code-signed, so the system asks for confirmation once:

- **macOS (Gatekeeper):**
  - On macOS 15 and later: run the file once and let it be blocked. Then open System Settings → Privacy & Security, scroll to the message about `workspace-server`, and press "Open Anyway".
  - On older macOS: Control-click the file and choose Open.
  - From Terminal, `xattr -d com.apple.quarantine workspace-server` removes the quarantine mark.
- **Windows (SmartScreen):** press "More info", then "Run anyway".
- **The firewall** asks once whether to allow incoming connections. Allow them; on Windows, tick **Private** networks. Devices connect to the server, so without this they cannot reach it.
  - On macOS the question comes back after each update, because the file changes.

## Running

**Open the program file:** double-click it, or run `./workspace-server` (macOS, Linux) or `.\workspace-server.exe` (Windows) in a terminal from its folder.

- The server starts in the background, without a window, and the browser opens its web page, `http://localhost:47800/`. On Windows a console window may flash as the file opens; it stays only to show why the server did not start.
- **The page asks for the server folder,** the folder where everything of your server is kept (see "Where your data lives"):
  - the first time, press **Choose a folder** (Выбрать папку), type or paste a path or press **Browse…** (Выбрать…), and confirm **a new server** there. An empty folder is best, or one that does not exist yet;
  - later, the folders opened in this browser before are listed: press **Open** (Открыть) beside yours.
- **Until a folder is open, devices cannot connect.** Every start by hand asks again, unless the server starts at login: then it opens its folder by itself, at login and when you open the file (below).
- On macOS, a double click in Finder opens the file in Terminal. Its window says that the server runs, and you can close it: the server goes on. To have it close by itself, set Terminal → Settings → Profiles → Shell → "When the shell exits".
- **If the server is already running,** no second one starts: the browser opens the running server's page.
- **Closing the browser tab does not stop the server.** To see its page again, open the file again.
- **To stop it,** press **Stop** on the page, or run `stop` (see "Commands"). Otherwise it runs until you log out.

A new server has an entry for the `todo` app already, so the todo app can pair right away.

## Starting at login

On the web page, open **Server** and, under **Settings**, turn on **Start at login** (Запускать при входе в систему). It takes effect at once, and the server goes on running.

- **From the next login on,** the server starts by itself in the background, with no window, and opens the folder that is open now. If you change the folder on the page later, the next login opens the new one.
- **If you open the program file yourself,** it opens that folder too, without asking.
- **If the folder cannot be opened,** say because its disk is not connected, the page says why, and the server opens it by itself as soon as it can. It never makes a new empty server in place of a missing one.
- **Stopping the server does not turn this off:** it starts again at the next login. To turn it off, use the same switch; your server and its data stay.
- **If you move or rename the program file,** it no longer starts at login: open it at its new place and turn the switch on again.
- **If you turn the server off in the system's own settings,** such as Task Scheduler, the switch shows it as off too, and turns it on again.
- **The switch cannot be used** in a server started with `start -dir` (see "Commands").
- It registers a LaunchAgent on macOS, a logon task for your user on Windows (no administrator rights needed), or a `systemd --user` service on Linux. **On Windows,** a console window may flash briefly at login.
- **After a crash,** macOS and Linux start again a server they started themselves; on Windows it starts at the next login, or when you open the file.

## Commands

Run them in a terminal, from the program's folder:

```
./workspace-server stop      # macOS, Linux
.\workspace-server.exe stop  # Windows
```

| Command | What it does |
| --- | --- |
| none | The same as opening the file: starts the server in the background, or shows the page of the one that runs |
| `start` | Runs the server in this terminal, with its log; it ends with Ctrl+C or the window. A server already running on the same folder is stopped first |
| `stop` | Stops the server, like **Stop** on the page. Nothing is deleted, and if the server starts at login, it does so at the next one |
| `delete` | Removes the server from the computer; see "Removing it" |
| `version` | Prints the version |

| Flag | With | What it does |
| --- | --- | --- |
| `-dir <folder>` | `start`, `stop`, `delete` | The server folder. `start` makes a new server there when there is none |
| `-background` | `start` | Turns on the start at login and runs the server in the background. On Windows it also lists the program in Settings → Apps |
| `-open` | `start` | Opens the web page in the browser |
| `-http <port>` | `start` | The port of the web page, for this run only |
| `-udp <port>` | `start` | The port devices connect to, for this run only |
| `-yes` | `delete` | Deletes without asking |

- **Without `-dir`** the commands take the server that runs, or the one that starts at login. If there is neither, `start` has the web page ask for the folder.
- **A server started with `-dir`** is a separate one: the switch "Start at login" cannot be used in it, and removing it leaves the program file alone. With `-background` too, that folder becomes the one that opens at login, and the server that did so until now stops.
- **`start` takes the place of a background server** of the same folder: once you close the terminal, no server runs until the next login or until you open the file.
- **`-http` and `-udp` do not go with `-background`:** change the ports on the web page instead, where they stay.

## The web page

`http://localhost:47800/` opens only on this computer; other devices cannot reach it. It starts in the browser's language (English, Russian or Polish) and the system's light or dark theme; the two buttons at the top right change them, and the browser remembers the choice. It has three sections:

- **Server** (Сервер):
  - at the top, the server itself: its name, whether it is the main or a linked one, and whether devices can connect. A red line under it means they cannot at the moment (the reason is in `settings/server.log` in the server folder), and the server keeps trying. A line about the `.local` name means it is not published: devices then find the server only at the addresses they know, and lose it if the computer's address changes. Under them, the server's ID and `.local` name, each with a copy button, and the computer's addresses;
  - **Settings** (Настройки): the name devices see, the **Device sync port** (Порт синхронизации устройств: the UDP port devices connect to), the **Port of this page** (Порт текущей страницы: the HTTP port) and the **Server folder** (Папка сервера), where everything of this server is kept (see "Where your data lives"); **Change** beside each opens a small window to change it. Above them is the switch **Start at login** (Запускать при входе в систему); see "Starting at login";
  - **Upstream server** (Связь с главным сервером): links this server to a main one, as a laptop's server is linked to the PC's; on a main it is the last line of Settings, with **Link…**, and on a linked server a part of its own; see "A laptop as a second server";
  - **Stopping and deleting** (Остановка и удаление), outlined in red: three actions, each of which asks first:
    - **Stop** (Остановить) stops the server, like `stop`. Your data is kept, and a server that starts at login starts again at the next one.
    - **Delete data** starts the server over as if it were new: every app's files, the list of apps and the paired devices are deleted, and every device must pair again. The name, the ports and the server folder are kept. The question lists each app's data, with **Open folder** beside it so that you can copy the files elsewhere first.
    - **Delete everything** (Удалить всё) stops the server and removes it from the computer, like `delete`: its folder with all the data, the program file and the autostart.
- **Devices** (Устройства):
  - **Pair a device** at the top opens the pairing code; on a server linked to a main, devices pair with the main instead;
  - lists servers linked to this one first, under **Linked servers**, then your devices (under **Devices** when there are linked servers), each once, however many apps are paired on it: its name, "Connected now" or when it was last seen, when it was paired, and the number of its apps. Clicking that number lists the apps on the device, each with when it paired and whether it is connected now;
  - the pencil renames a device, say "Alex's phone" instead of "iPhone";
  - the trash can (**Delete**) ends a device's access for all its apps, after a question; in the list of its apps, the crossed-out link icon (**Disconnect**) ends one app's. To sync again, the app pairs again;
  - if two cards are one device (paired before the server knew), open one's apps and move them to the other with the arrows icon; the arrows also move an app to a device of its own.
- **Apps** (Приложения):
  - lists each app as a card: its name, with a folder icon (**Open folder**, once the app has a folder: the first write makes it) and a trash can (**Delete**) at the right of it, and its ID under it; the space its files take of its quota (the sizes in MB, GB or TB, whichever fits, over a bar), with **Change** at the right; and below them two tiles: the last write and the number of its devices, with how many are connected now. When there are any, clicking the devices tile lists them, the connected ones first, then the most recently seen: each with when it paired, and at the right either "Connected now" or when it was last seen, and a crossed-out link icon (**Disconnect**), as on the Devices page. A device names itself by its system and browser, such as "iPhone Safari", with "(PWA)" when the app runs installed;
  - the folder icon opens the app's folder in Explorer, Finder or your file manager (hover over it to see the path), on the computer the server runs on (the page is open only there); the window may open behind the browser;
  - **Change** (Изменить) sets how much space the app's files may take together on this server, in MB, from the space they take already (at least 10 MB) up to the free space of the disk; 50 MB by default. It cannot be set under the space the files take. Once the files reach it, devices cannot add more until you raise it or remove files in the app. The field takes digits only. With a laptop's server linked to the main, the quota is the same on both: change it on either page, and the other takes it; if it was changed on both while they were apart, the later change counts;
  - **Diverged: choose on a device** marks an app whose copies here and on another server, which it names, differ: the app does not sync between the two until you choose on a device which copy to keep (see "When the two copies differ");
  - **Held by the quota**, on a server linked to a main, marks an app that cannot sync with the main because its files would go over the quota here or on the main: raise the quota on the main's page, or remove files in the app on a device. The server keeps trying;
  - here you add an app (its id, a name and its quota; Windows' device names such as `con` or `nul` cannot be an id), or delete one together with its files and devices. Deleting shows exactly what goes, offers to open the app's folder first so that you can copy its files elsewhere, and asks you to type the app's id.

## Pairing a device

1. On the web page, open **Devices** and press **Pair a device**. It shows a pairing code as a QR code, with **Copy the code** under it, to paste the code instead. If another app on the same device is paired already, choose that device under **Device group** first: the page then shows the device once, with both apps. The server cannot tell this by itself.
2. In the app on your device, open its sync settings, and scan the QR code or paste the text.
3. The device connects and is paired. From now on it syncs by itself whenever the app is open and the server is reachable.

**About the code:**

- A code works for **one device** and for **10 minutes**; while the Pair a device window is open, a new one replaces it by itself when it runs out. "Get a new code" makes a fresh one at once and cancels the old one.
- There is no "confirm" button: having the code proves you were at the server's screen.
- The code contains no password for later. The device gets its own access key during pairing, and the server keeps only a hash of it.

If a device asks for an app the server does not serve yet, the page offers to add that app with one click. Then pair again.

## A laptop as a second server

![How the PC's main server, the laptop's server and the devices connect: at home, away, and when the laptop becomes the main](images/connections.svg)

The PC runs the main server, and a laptop can run a second one that keeps a copy of every app's data on its own disk. At home your devices sync with the PC; away from home they sync with the laptop's server without pairing again, and the two servers exchange the changes when the laptop is back.

### Setting up the laptop

1. Install workspace-server on the laptop as on any computer (see "Installing"), and open its page.
2. Get a pairing code from the main server: on the PC's page, **Devices** → **Pair a device**, or from a phone paired with it (in todo: Sync → Pair another device).
3. On the laptop's page, open **Server** and press **Link…** on the **Upstream server** line. Paste the code and press **Link**, or press **Scan with the camera** and hold the QR code up to the laptop's camera.
4. The laptop's server is now linked to the main: the two now have the same apps (the laptop takes the main's, and the main the laptop's), copy their data, and the laptop shows the link's state.

Linking deletes nothing by itself. If both servers already hold an app's data and it differs, the two copies have diverged: see "When the two copies differ" below. From then on an app added or deleted on either server is added or deleted on the other too, its data included, as soon as the two can reach each other. A server that other servers are linked to cannot be linked to another main itself.

### Pairing on the laptop

A device pairs with either server, once, and the other knows it too. On the laptop's page, open **Devices** and press **Pair**, as on the main's page: the code is the laptop's own, and works even while the main is out of reach. A device paired on the laptop syncs with the laptop at first; once the two servers have met, the main knows it too, and the device then syncs with the main whenever it can reach it, without pairing again. The laptop's own browser pairs the same way.

### At home and away

- **At home** the devices sync with the main, and the laptop's server keeps its copy in step with the main's.
- **Away**, with the main out of reach, devices paired with the main sync with the laptop's server instead, without pairing again: the main told them about it. The laptop keeps the changes.
- **Back home**, the laptop sends the main what changed, and takes what changed on the main. If both sides changed the same data, the two copies have diverged (below).
- A device paired while the laptop could not reach the main syncs with the laptop only after the two have met again.

### When the two copies differ

If the same data of an app changed on both servers while they were apart, or they are linked for the first time each holding different data, the two copies of the app have **diverged**. Neither server merges or picks one by itself:

- the laptop keeps its own copy, and the main its own; the app stops syncing between the two servers until you choose, while your devices go on syncing with whichever server they reach, and other apps sync as usual;
- the app on every device, on either server, asks which copy to keep: the main's or the laptop's. The first answer counts, for all of the app's data; a later one changes nothing;
- the copy you keep replaces the other on the other server, all of it, and the app syncs again. Your devices then merge what they hold with it, as they always do, so a change made only in the other copy comes back from the device that made it;
- a choice made while the two servers cannot reach each other takes effect when they next meet, however much later, and the copy you did not keep is replaced as it is then, with whatever was written to it after you chose: a device that still holds such a change brings it back, one that has been wiped or is never opened again does not.

While an app's copies have diverged, the laptop cannot be made the main in the planned way: choose first. Meanwhile the **Apps** page of each server marks the app as diverged, naming the other server, and the laptop's **Upstream server** lists it as waiting for a choice.

### Keeping an eye on it

- The laptop's **Upstream server** shows the main, whether it is connected, when it was linked, the last sync and the apps synced. If an app writes to the main too often within a minute, it stops syncing with the main, so that a runaway app does not keep rewriting the data on both servers; the section lists it, and its devices still sync with the laptop. Press **Resume** beside it to sync it with the main again at once; a restart of the laptop's server resumes it too. If the app keeps writing that often, it stops again.
- If an app's files would go over its quota, here or on the main, the app cannot sync with the main: the laptop's **Upstream server** lists it as held by the quota, and its card on the **Apps** page says so. Raise the quota on the main's page, or remove files in the app on a device; the laptop keeps trying, and the app syncs once its files fit.
- The main's **Devices** lists the laptop's server under **Linked servers**: its name, "Connected now" or when it was last seen, and when it was paired. The pencil gives it a name of yours, for the main's page and the apps; the laptop's server keeps its own name, which its page shows. **Details** shows its ID, addresses and UDP port. The trash can (**Delete**) there stops it syncing with the main; its data stays on the laptop.
- The laptop's **Devices** shows the same devices as the main's. A device renamed, regrouped or deleted on either page changes on the other too, at once while the two are connected and otherwise when they next meet; if a device was renamed on both meanwhile, the later name stays. Above them, under **Servers of the family**, the main comes first ("Main server", when the laptop linked to it, and whether the link is connected now), then the other servers linked to the main; they are renamed, deleted and made the main on the main's page.
- A device connected to any of your servers shows "Connected now" on every server's page; when it is connected through another server, the page says which: "Connected through Laptop". When it was last seen is the latest any server saw it.
- **Deleting on the laptop** asks where: **Only on this server** removes the app (with its data on the laptop) or the device from the laptop alone, and the main keeps it; **Delete everywhere** removes it from both. The main's page deletes everywhere only, since the laptop syncs through it. If the laptop is later made the main, what was deleted only on it comes back.
- **Unlink** on the laptop's page makes it a main again. No data is deleted on either side, and the main's devices no longer sync through the laptop: the laptop forgets them, and a device pairs with it again to use it on its own. If the main cannot be reached at that moment, the page says so: remove the laptop on the main's page later.

### Making the laptop the main

The laptop's server can take the main's role over: when the laptop becomes the computer you rely on, or when the PC breaks. Devices then pair with the laptop, and the PC's server, if it is still there, syncs through the laptop as the laptop used to through the PC. No device pairs again, and nothing is deleted.

- **While the PC is reachable:** on the laptop's page, open **Server** → **Upstream server** and press **Make this server the main**, or on the PC's page, open **Devices** → **Linked servers** and press **Make it the main** on the laptop's card. Confirm. The two servers first make their data the same, then the PC's server hands its role over and links to the laptop's; any other server linked to the PC follows by itself.
- **While the PC cannot be reached** (switched off, away, broken): press **Make this server the main** on the laptop's page. The page asks again and says what happens next:
  - the laptop's server becomes the main at once;
  - if the PC's server still runs, both act as the main until they meet again; devices sync with whichever one they reach;
  - when the two meet, the one made the main later wins: the PC's server steps down by itself and syncs through the laptop's; where both changed an app meanwhile, the copies have diverged, and your devices ask which to keep. The copy you keep replaces the other, and a change only the other held comes back only from a device that still has it (see "When the two copies differ").
- **If the PC is gone for good,** the laptop's page lists it among the servers it waits for. Once you know it will not come back, remove it under **Devices** on the laptop's page.
- **Devices** keep working throughout: a device paired with the PC finds the laptop's server as the main and from then on treats it as the server it is paired with.

## Updating

1. Stop the server: **Stop** on its page, or `stop`.
2. Put the new file in place of the old one, with the same name in the same folder.
3. Open the file.

Your data, settings and pairings are kept, and devices do not need to pair again. On macOS, confirm the Gatekeeper and firewall questions again.

## Removing it

Run `delete`, or press **Delete everything** on the web page, or, on Windows, uninstall "workspace-server" in Settings → Apps.

- It shows what goes, including the path of the program file, and asks `Delete all of this? [y/N]`. Only `y` deletes; Enter keeps everything.
- It stops the server, stops it starting at login, and deletes its `WSSData` folder, with the settings and the apps' data, and the program file.
- Only the server's own files are deleted: if there is anything else in `WSSData`, that stays, and so does the folder you chose around it. Servers in other folders are not touched.
- If the server does not run and does not start at login, `delete` cannot know its folder. It then says that the data stays; name the folder with `-dir`, or delete it by hand.
- **This deletes the server's copy of every app's data and all pairings.**
  - The devices keep their own copies; turn sync off in each app.
  - To keep an app's files, open its folder with the folder icon in its card on the Apps page, and copy the files elsewhere first.
- `delete -yes` deletes without asking.
- **Left behind:**
  - Firewall entries. Windows keeps the rule created on the first run; removing it needs administrator rights: Windows Security → Firewall & network protection → Allow an app through firewall. On macOS the entry is in System Settings → Network → Firewall → Options.
  - On Windows, if you delete the program file by hand, its entry in Settings → Apps stays. Windows does not clean it up.

## Where your data lives

Everything of a server is in one folder named `WSSData`, inside the folder you choose on the page:

```
WSSData/README.txt                 what the folder is
WSSData/apps/<id>/                 an app's files, in the folders the app chose
WSSData/apps/<id>/.wss/            the server's own records for the app, not the app's data
WSSData/settings/config.json       name and ports
WSSData/settings/identity.json     the server's identity; if it is lost, every device pairs again
WSSData/settings/apps.json         the apps this server serves
WSSData/settings/devices.json      paired devices
WSSData/settings/upstream.json     the link to the main server, on a server linked to one
WSSData/settings/family.json       on a server that took the main's role over
WSSData/settings/server.log        the log; it never grows past 1 MiB
WSSData/settings/server.lock       keeps a second server off this folder
WSSData/settings/server.port       the web page's port, only while the server runs
```

Nothing is kept anywhere else, except the folder's path in the autostart.

- **Leave `WSSData` as it is** while the server runs. Do not change, move, rename or delete it or anything in it, or the apps' data can be lost; its `README.txt` says the same.
- **Do not share the folder,** and do not keep it in a shared cloud folder. `settings` holds the server's private key and what it knows of your devices: whoever has it can pose as your server on your network.
- **Changing the folder:** on the web page, under Server, press **Change** beside **Server folder**, type or paste a path, or press **Browse…** (Выбрать…), and press **Continue** (Продолжить). The page shows what it found and asks first:

  | In that folder | What you can do |
  | --- | --- |
  | no server | **Move** (Перенести) this server there: with its settings, paired devices and the apps' files; devices stay paired, and the old folder is cleared. Or **Start a new server** (Начать новый сервер) |
  | the apps' files, but no server | start a new server with that data |
  | another server | open it |

  - The server makes a `WSSData` folder inside the folder you choose. If you choose a `WSSData` folder itself, it is used as it is, with no second `WSSData` inside it. A folder that does not exist yet is created.
  - If the page's port is another one in that folder, the page moves to it by itself.
  - If the server in the new folder cannot start, the former one comes back, and the page says why.
- **Several servers** can lie in different folders and have nothing in common: each has its own devices, apps and settings. One is open at a time.
  - While another one is open, the devices of the first do not sync: for them their server is out of reach. They stay paired and go on by themselves once you open its folder again.
  - A device syncs with the server it is paired with. If you pair it with another one, its app brings its own data along: in the todo app, the lists of the device and of that server become one.
- **Backing up:** stop the server and copy `WSSData`.
- **Moving to another computer:** stop the server, copy `WSSData` there, start the program and choose the copy on the page. Every pairing keeps working. The devices find the server at its new address by its `.local` name; if one does not, pair it again.
- **Never run the original and a copy at once.** To your devices they are the same server: each device syncs with whichever answers, and the two drift apart unnoticed. The page warns you when you open a copy of the server that is open; it cannot know of a copy on another computer.
- **Each app's data** is stored exactly as the app sent it, as plain files.
  - A change replaces a file; no previous versions are kept. A `history/` folder left by an earlier version of the server is not used any more, and can be deleted.
  - The folder icon in an app's card on the Apps page opens the app's folder. The files there are plain files, readable by any program; the `.wss` folder beside them is the server's own.
  - Each app's files may take up to 50 MB together by default (1 MB here is 1024 × 1024 bytes, as Windows counts): the app's quota. Choose another when you add the app, or change it later on the Apps page.
- **Writes are atomic:** a crash or power loss leaves either the old file or the new one, never half of one.
- **`apps.json`** can be edited by hand while the server runs. The change takes effect within a few seconds.
- **One server per folder:** two servers cannot use one folder at the same time.

To run a second server beside the first, by hand and on other ports:

```
./workspace-server start -dir <folder> -http <port> -udp <port>
```

It opens the server in that folder, or makes a new one there. `stop -dir <folder>` and `delete -dir <folder>` act on such a server only; they leave the autostart and the program file alone.

## Ports and network

- **UDP 47801** is for devices: they connect and sync here. The page calls it the **Device sync port**.
  - Changing it means **every device must pair again**, because devices remember it. The page warns you.
- **HTTP 47800** is for the web page, on this computer only. The page calls it the **Port of this page**.
  - You can change it freely; the page moves to the new port.
- **Address changes are picked up by themselves.** The server checks the computer's addresses every 30 seconds. On a change, devices reconnect by themselves.
- **VPNs:** a VPN on the computer does not get in the way of devices on the local network.

## Troubleshooting

- **A device cannot connect:**
  - Check that the device and the computer are on the same network. A guest network with "client isolation" blocks devices from each other.
  - Check that the firewall allows `workspace-server` (on Windows, for **Private** networks).
  - Check that the server is running: the web page opens.
  - Check that the server folder is open: the page shows the server, not "Choose the server folder".
  - `settings/server.log` in the server folder says which addresses the server listens on.
- **"another server … has its web page on port …":** a server of another folder is running. Stop it as the message says, or start this one on other ports with `-http` and `-udp`.
- **"the web page's port is taken":** another program uses port 47800. Close it, or run the server with `start -http <port>`.
- **The pairing code expired:** the Pair a device window replaces it by itself; if it says the code expired, it could not reach the server for a new one: press "Get a new code" once the server runs. When pairing the laptop's browser, press "New code".
- **The app says the server does not know it:** the Pair a device window offers to add the app. Add it, then pair again.
- **The web page does not open:** check that the server is running. If you changed the HTTP port, use the new one; `settings/server.log` in the server folder names the page's address. Without an open folder the page is on port 47800.
- **The page says that the server folder cannot be opened:** it gives the reason. A disk that is not connected: connect it, and the server opens the folder by itself. If the folder has moved, choose it at its new place.

## Known limits

- **Scope:** local network and IPv4 only. No accounts; the server never merges what two devices wrote.
- **Windows:** finding the server by its `.local` name takes about a second, but devices also have its IP addresses.
- **In the background** the server has no window. Only the Stop button on the web page, or `stop`, stops it.
- **Tested so far:**
  - the server and its `.local` name on macOS;
  - on macOS, before the commands changed (2027-01-01): `start` at login, `stop`, `delete`, the page's three server controls. Opening the file as it works now is not tried there;
  - on Windows 10 as a standard user: `start` at login, `stop`, `delete` (the program file included, even in a folder whose name holds quotes and spaces), the page's server controls, the log's size limit, and the background mode with no console window (all from a command line and the page's address, with nobody looking at the screen). Opening the file without a window is not tried by a person yet;
  - the server and its lock on Windows 10 as a standard user;
  - on Windows 10, by a person at the screen: the entry in Settings → Apps and its Uninstall button, and starting at login (no console window flashed);
  - iPhone Safari and Chrome, and Mac Chrome, as clients.
- **Linux: never tested.** The Linux files are built from the same code, but nobody has run the server on a Linux machine, and there is none to test it on. It may work; nothing here promises that it does.
- **Not yet tried:** Mac Safari and Android as clients.
- **A laptop as a second server** has so far been tried only with both servers on one Windows computer. Not yet tried: a PC and a laptop as two computers, a Mac as the laptop, its page in Safari, scanning a code with a real camera, and phones syncing through the laptop's server.
- **Away from home,** two things may keep a device from the laptop's server, and neither has been tried yet:
  - with no network at all (Wi-Fi off), the laptop's own browser may not reach the server on the same laptop; the app keeps working on its own and syncs once a network is back;
  - on a hotel or café Wi-Fi that keeps devices apart, and possibly on your phone's hotspot, the phone may not find the laptop.
- **Docker:** a Docker image for a NAS is a later step.

## Building from source

You need Go 1.27, and Node.js with pnpm for the web page, which the program carries inside.

```
node scripts/build.mjs 1.2.3
```

This builds the page, then the program for every system, into `dist/`: the same files as a release, with `SHA256SUMS`. Put your own version in place of `1.2.3`; without one the command builds nothing. With `dev` in its place you get a development build, which cannot start at login and opens only the server folders that a development build made. The tests:

```
go test -race ./...
```

A program built with a plain `go build` and without the page still works, but its page only says how to build it.

How it works inside, why it was built this way, and how releases are made: [architecture.md](architecture.md).
