# Home Clipboard

A private place to pass text and files between your own devices, such as a desktop and a phone, at home.
It runs on a computer in your house and is reachable **only from your home network**. It never contacts the internet.

<p align="center">
  <img src="docs/demo.gif" alt="A message typed on the phone appears on the desktop, which copies it. A picture dropped on the desktop appears on the phone, which copies it." width="100%">
</p>

## What it does

- Send a message from one device and it shows up on the others instantly, with no refreshing.
- Share files by attaching them, dragging them onto the page, or pressing Ctrl+V on a screenshot.
- **Paste & send** shares whatever you just copied on that device, text or picture, in one tap.
- Every item has a **Copy** button, so you don't have to download it:

  | Item | What Copy does |
  | --- | --- |
  | Text, links, code | copies the text |
  | Images | copies the picture itself |
  | Text files (.txt, .md, .json, …) | copies the file's contents |
  | PDFs, zips, videos, other files | copies a home-network link to the file (browsers can't put these on the clipboard) |

- Every item also has **Download** (and **Open** where the browser can show it).
- Filters, search, delete, automatic clean-up after 24 hours / 7 days / 30 days, or never.
- A QR code to open the page on your phone, and a list of signed-in devices you can sign out.
- Light and dark mode: it follows each device's setting, or pick Light or Dark in Settings.

<p>
  <img src="docs/desktop.png" alt="Home Clipboard on a desktop" width="640">
  <img src="docs/phone.png" alt="Home Clipboard on a phone" width="200">
</p>

## Get started

1. **Download** the program for the computer that will run it (ideally one that's always on) from the
   [Releases](../../releases) page:

   | Computer | File |
   | --- | --- |
   | Windows | `home-clipboard-windows-x64.exe` |
   | Mac with Apple chip (M1 and later) | `home-clipboard-mac-apple-silicon` |
   | Mac with Intel chip | `home-clipboard-mac-intel` |
   | Raspberry Pi 4/5 (64-bit OS), Linux arm64 | `home-clipboard-linux-arm64` |
   | Raspberry Pi with a 32-bit OS, including Pi Zero and Pi 1 | `home-clipboard-linux-arm` |
   | Linux PC or NAS | `home-clipboard-linux-x64` |

2. **Run it.**
   - *Windows:* double-click it. If Windows SmartScreen appears, choose *More info › Run anyway*.
     When the firewall asks, allow it on **private networks**.
   - *Mac:* in Terminal, run `chmod +x home-clipboard-mac-*` and then `./home-clipboard-mac-apple-silicon`.
     If macOS blocks it, go to *System Settings › Privacy & Security* and click *Open Anyway*.
   - *Linux / Raspberry Pi:* `chmod +x home-clipboard-linux-*` then `./home-clipboard-linux-arm64`.

   The window shows the address to open (like `https://192.168.1.20:8443`) and your **PIN**.
   It keeps everything in a `home-clipboard-data` folder next to where you started it.

3. **Open the address** on each device. The first time, the browser warns that the connection isn't private.
   That's expected: Home Clipboard made its own certificate. Choose *Advanced › Continue* (wording varies).
   Name the device, type the PIN, and you're in. Each device stays signed in.

4. **Optional: remove the warning for good.** Open `/cert` on a device (there's a link on the sign-in page and
   under Settings › Security) and follow the steps for that device.

On a phone, open the page in the browser and use *Add to Home Screen* so it opens like an app.

## Tips

- **Keep the address from changing:** in your router's settings, give the computer a fixed IP
  (often called *DHCP reservation* or *static lease*). Otherwise the address can change after a restart.
- **Forgot the PIN?** Close the program and start it again with `-reset-pin`. It prints a new PIN.
  Your messages, files and signed-in devices stay.
  - *Windows:* open the folder with the `.exe`, click the address bar, type `cmd` and press Enter.
    Then run `home-clipboard-windows-x64.exe -reset-pin`.
  - *Mac / Linux:* in Terminal, in the program's folder, run it with `-reset-pin`,
    for example `./home-clipboard-mac-apple-silicon -reset-pin`.
- **Back up or move it:** copy the `home-clipboard-data` folder. It holds messages, files, settings and the certificate.
- **Don't** set up port forwarding for it on your router. It refuses outside connections anyway.

### Options

| Option | Default | What it does |
| --- | --- | --- |
| `-port 8443` | 8443 | Port to listen on |
| `-data <folder>` | `home-clipboard-data` | Where messages, files and settings are kept |
| `-max-upload 4096` | 4096 | Largest upload, in MB |
| `-reset-pin` | | Set a new random PIN and print it |

### Start it automatically

- *Windows:* press Win+R, type `shell:startup`, and put a shortcut to the `.exe` in that folder.
- *Mac:* *System Settings › General › Login Items*, add the program.
- *Linux / Raspberry Pi* (systemd): save this as `/etc/systemd/system/home-clipboard.service`, adjusting
  the user and paths, then run `sudo systemctl enable --now home-clipboard`. Read the PIN with
  `journalctl -u home-clipboard`.

  ```ini
  [Unit]
  Description=Home Clipboard
  After=network-online.target
  Wants=network-online.target

  [Service]
  User=pi
  WorkingDirectory=/home/pi/home-clipboard
  ExecStart=/home/pi/home-clipboard/home-clipboard-linux-arm64
  Restart=on-failure

  [Install]
  WantedBy=multi-user.target
  ```

## How it stays private

- **Home network only.** The server answers only devices with home-network addresses (`192.168.x.x`, `10.x.x.x`,
  `172.16–31.x.x`, and the local IPv6 ranges) and refuses everything else. It also refuses requests made under
  unknown domain names, which blocks "DNS rebinding" tricks by websites.
- **Nothing from the internet.** Scripts, styles, icons and the QR code all ship inside the program, and the page
  uses your system's fonts. A strict Content-Security-Policy tells the browser to block any outside connection.
- **Encrypted.** Everything travels over HTTPS, so other devices on your Wi-Fi can't read it.
  The certificate authority Home Clipboard creates is limited to home-network addresses,
  so even if its key leaked it couldn't be used to impersonate real websites.
- **PIN.** New devices need the PIN. After 5 wrong tries, each further try waits longer (up to an hour).
  PINs are stored hashed, and sign-in cookies are HTTP-only.
- **Shared files can't run as the app.** Files open in a browser sandbox, so an uploaded web page can't act as you.
- Your data lives only in the `home-clipboard-data` folder, which is never committed to this repository.

## Build from source

You need [Go](https://go.dev/dl/) 1.24 or newer. The build downloads one small library (a QR code generator);
the finished program needs no internet.

```sh
go build -o home-clipboard .
go test ./...
```

To release, publish a release on GitHub with a new tag such as `v0.1.0` (or push the tag). The release workflow
builds every platform and adds the downloads to it within a few minutes (see `.github/workflows/release.yml`).

After changing how the app looks, remake the demo GIF at the top with `tools/demo/make-demo.sh`
(see [tools/demo](tools/demo/README.md)).

The project website lives in `site/` and is published to GitHub Pages by `.github/workflows/pages.yml`.

## License

[MIT](LICENSE): free to use, change and share, including in other projects. Keep the copyright notice.
