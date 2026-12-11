# Home Clipboard

A private place to pass text and files between your own devices (desktop and phone) at home.
It runs on a computer in your house and is reachable **only from your home network**. It never contacts the internet.

> Status: **mockup stage.** The clickable mockup (desktop + phone screens) lives here:
> https://claude.ai/artifact/AzCyt1VbiKaPgLJLg4jSaR

## What it does

- Send a text message from one device and it shows up on all the others.
- Share files by attaching, dragging and dropping, or pasting a screenshot (Ctrl+V).
- Every item has a **Copy** button, so you don't need to download it:
  | Item | What Copy does |
  | --- | --- |
  | Text, links, code | copies the text |
  | Images | copies the picture itself |
  | Text files (.txt, .md, .json, …) | copies the file's contents |
  | PDFs, zips, videos, other files | copies a home-network link to the file (browsers can't put these on the clipboard) |
- Every item still has a **Download** button.
- Filters (All / Text / Images / Files), search, delete, and optional auto-delete after a set time.
- A QR code so a phone can open the page without typing an address.

## How it stays private

- The server only accepts connections from private home-network addresses
  (`192.168.x.x`, `10.x.x.x`, `172.16–31.x.x`, and the IPv6 local ranges). Everything else is refused.
- The page loads nothing from the internet: all scripts, styles and icons ship with the app, and it uses
  your system's fonts. A strict Content-Security-Policy makes the browser block any outside request too.
- Messages and files are stored on the server's own disk, in one folder you choose.
- Don't set up port forwarding for it on your router.

## Open decisions (before building)

1. **Which computer will run it?** (Windows PC, Mac, Linux, Raspberry Pi, NAS with Docker.)
2. **HTTPS or plain HTTP?** Browsers only allow the Copy-image button and the phone share sheet on
   HTTPS pages. Copying text works on plain HTTP too. HTTPS on a home network means a self-signed
   certificate, so each device shows a one-time warning.
3. **Passcode?** An optional PIN would keep guests on your Wi-Fi out.
