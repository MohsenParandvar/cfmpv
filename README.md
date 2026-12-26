<div align="center">

# cfmpv

**Watch together, each on your own player.**

Everyone opens their own copy of a video in [mpv](https://mpv.io).
Play, pause and seek stay in sync.

<img src="docs/app.png" alt="The desktop app" width="480">&nbsp;
<img src="docs/web.png" alt="The web remote" width="260">

</div>

- **Light and fast.** No video is uploaded or streamed through the server.
- **One invite link.** Friends paste it into the app and they are in.
- **Web remote.** Open the link on your phone to pause or skip.
- **Your own server.** Cloudflare (free plan works) or any machine you have.

## Start watching

1. Install [mpv](https://mpv.io) and get cfmpv from [Releases](https://github.com/MohsenParandvar/cfmpv/releases).
2. Enter a server address (see below), press **Random** for a room code, then **Copy invite** and send it to your friends.
3. Choose your video and press **Start and sync**.

Friends only need to paste the invite link into the **Server** field.

> Anyone with the invite link can control the room. Share it only with your friends.

## Get a server

Only one person in the group needs to do this.

### Cloudflare, from the app

Press **Deploy mine**. Your browser opens Cloudflare with the right permissions
already selected: create the token, paste it into the app, done. The token is
not saved.

If your Cloudflare account has never used Workers, open *Workers & Pages* in the
dashboard once to get your `workers.dev` address.

<details>
<summary>Cloudflare, from the command line</summary>

```sh
cd worker
npm install
npm run deploy
```

</details>

### Your own machine

```sh
docker build -t cfmpv-server .
docker run -d --restart unless-stopped -p 8787:8787 cfmpv-server
```

Or without Docker: `go run ./server -addr :8787`.

Use `http://your-server:8787` in the app. For access over the internet, put it
behind HTTPS (for example `caddy reverse-proxy --from watch.example.com --to :8787`)
or pass `-tls-cert` and `-tls-key`. Rooms are kept in memory, so they reset when
the server restarts.

## Build the app

Needs Go 1.23+ and a C compiler. On Linux also `libgl1-mesa-dev xorg-dev`.

```sh
go build -o cfmpv ./client
```

On Linux the file dialog comes from your desktop (XDG portal, `zenity` or
`kdialog`). Windows uses the Explorer dialog.

<details>
<summary>Optional: "Sign in with Cloudflare" instead of a token</summary>

Create an OAuth client in the Cloudflare dashboard (*Manage account → OAuth clients*):

- authentication method: **None (PKCE)**
- redirect URL: `http://localhost:53682/callback`
- scopes: `workers-scripts.write`, `account-settings.read`

Then build with its ID, or set the repository variable `CF_OAUTH_CLIENT_ID` for releases:

```sh
go build -ldflags "-X main.oauthClientID=YOUR_CLIENT_ID" -o cfmpv ./client
```

A private client only works for members of your own account. To let others use
it, make it public, which requires verifying a domain.

</details>

## Project layout

| Folder | What it is |
| --- | --- |
| `client/` | Desktop app (Go, Fyne) |
| `worker/` | Cloudflare Worker and the web page |
| `server/` | The same server for your own machine |

## Test

```sh
go test ./...

# End to end with real mpv (Linux). Start a server first.
CFMPV_E2E_WORKER=http://127.0.0.1:8787 CFMPV_E2E_MEDIA=/path/to/long-video.mp4 go test -v -run E2E ./client
```
