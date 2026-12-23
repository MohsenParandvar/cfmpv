# cfmpv

Watch videos together: every viewer plays their own copy (local file or direct
HTTP/HTTPS link) in mpv, while pause, resume and seek are kept in sync through a
Cloudflare Worker.

## Deploy the Worker

```sh
cd worker
npm install
npm run deploy
```

## Run the client

Requirements: [mpv](https://mpv.io) on `PATH`, next to the app, or selected in the app.

On Linux the file dialog comes from the XDG desktop portal, with `zenity` or
`kdialog` as alternatives. Windows uses the standard Explorer dialog.

```sh
cd client
go build -o cfmpv .   # Linux needs: libgl1-mesa-dev xorg-dev
```

Enter the Worker URL, pick a room code and a file, and press **Start and sync**.
Anyone who knows the room code can control playback, so choose a hard-to-guess one.

The Worker and the client share a protocol; update both together.

## Test

```sh
cd client && go test ./...

# End to end (Linux, needs mpv): run `npm run dev` in worker/ first.
CFMPV_E2E_WORKER=http://127.0.0.1:8787 CFMPV_E2E_MEDIA=/path/to/long-video.mp4 go test -v -run E2E
```
