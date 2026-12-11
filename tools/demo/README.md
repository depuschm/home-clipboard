# Demo GIF

Rebuilds [`docs/demo.gif`](../../docs/demo.gif), the animation at the top of the main README, from the app as it is
in this repository. Run it again whenever the app's look changes.

The demo: a message typed on a phone appears on the desktop, which copies it; then a picture dropped on the desktop
appears on the phone, which copies it. It runs the real app with empty data in a headless browser, using an
iPhone-sized window for the phone, and checks that each copy really reached the clipboard. If the app has broken,
the script stops instead of making a GIF.

## What you need

These are only for making the GIF. The app itself doesn't need any of them.

- [Go](https://go.dev/dl/) 1.24 or newer (to build the app)
- [Node.js](https://nodejs.org/) 18 or newer
- Python 3 with Pillow: `pip install pillow`
- [ffmpeg](https://ffmpeg.org/) 5.1 or newer

The first time, install the browser the recording uses:

```sh
cd tools/demo
npm install
npx playwright install chromium
```

## Make the GIF

From the repository folder (on Windows, use WSL or Git Bash):

```sh
tools/demo/make-demo.sh
```

It takes well under a minute and overwrites `docs/demo.gif`. Have a look at it, then commit it.
The app runs on port 8449 while recording, so a copy you're already running on 8443 isn't touched.
Set `PORT=...` to use a different port.

## Files

- `make-demo.sh` builds and starts the app, then runs the two steps below.
- `record.js` drives the desktop and phone browsers and saves a screenshot of each for every frame.
- `compose.py` puts each pair into a browser window and a phone outline, draws the pointer and taps, and
  writes the GIF.
- `files/` holds the sample file and picture used in the demo.
