<div align="center">

# cfmpv

**Watch together, each on your own player.**

Everyone opens their own copy of a video in [mpv](https://mpv.io).
Play, pause and seek stay in sync.

<img src="docs/app.png" alt="The desktop app" width="480">&nbsp;
<img src="docs/web.png" alt="The web remote" width="260">

</div>

## How it works

A tiny **server** passes play, pause and seek between you and your friends.
The video never goes through it. One person sets the server up once; everyone
else just pastes an invite link.

## Watch

1. Install [mpv](https://mpv.io).
2. Download the app for **Windows** or **Linux** from [Releases](https://github.com/MohsenParandvar/cfmpv/releases/latest).
3. Paste your friend's invite link into **Server**, choose the video, press **Start and sync**.

Starting the room yourself? Enter your server address, press **Random**, then
**Copy invite** and send the link. You can also open it on your phone and use it
as a remote.

> Anyone with the invite link can control the room.

## Set up a server

Pick **one**. If you are not sure, pick Cloudflare.

### Option 1: Cloudflare (no machine needed, free plan works)

1. Press **Deploy mine** in the app.
2. Your browser opens Cloudflare. Sign in and create the token.
3. Paste the token into the app. Done.

First time using Workers? Open *Workers & Pages* in the Cloudflare dashboard
once, then try again.

### Option 2: Your own Linux server

Download and run it:

```sh
curl -L https://github.com/MohsenParandvar/cfmpv/releases/download/v0.2.0/cfmpv-server-linux-amd64.tar.gz | tar xz
./cfmpv-server
```

In the app, use `http://YOUR_SERVER_IP:8787` (open port 8787 in your firewall).

For an ARM machine such as a Raspberry Pi with a 64-bit system, replace `amd64`
with `arm64`.

<details>
<summary>Keep it running after you log out or reboot</summary>

Run this in the folder that holds `cfmpv-server`:

```sh
sudo install cfmpv-server /usr/local/bin/
sudo tee /etc/systemd/system/cfmpv.service >/dev/null <<'UNIT'
[Unit]
Description=cfmpv server
After=network.target

[Service]
ExecStart=/usr/local/bin/cfmpv-server
DynamicUser=yes
Restart=always

[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl enable --now cfmpv
```

</details>

<details>
<summary>Use a domain with HTTPS</summary>

With [Caddy](https://caddyserver.com):

```sh
caddy reverse-proxy --from watch.example.com --to :8787
```

Or give the server your certificate with `-tls-cert` and `-tls-key`.

</details>

## For developers

<details>
<summary>Build from source</summary>

Needs Go 1.23+. The app also needs a C compiler, and on Linux
`libgl1-mesa-dev xorg-dev`.

```sh
go build -o cfmpv ./client          # desktop app
go build -o cfmpv-server ./server   # server
docker build -t cfmpv-server .      # server as a Docker image
cd worker && npm install && npm run deploy   # Worker from the command line
```

</details>

<details>
<summary>"Sign in with Cloudflare" instead of a token</summary>

Create an OAuth client in the Cloudflare dashboard (*Manage account → OAuth clients*):

- authentication method: **None (PKCE)**
- redirect URL: `http://localhost:53682/callback`
- scopes: `workers-scripts.write`, `account-settings.read`

Build with `-ldflags "-X main.oauthClientID=YOUR_CLIENT_ID"`, or set the
repository variable `CF_OAUTH_CLIENT_ID` for releases. A private client only
works for your own account; making it public requires a verified domain.

</details>

<details>
<summary>Tests and layout</summary>

`client/` is the desktop app, `worker/` the Cloudflare Worker and web page,
`server/` the self-hosted server.

```sh
go test ./...

# End to end with real mpv (Linux). Start a server first.
CFMPV_E2E_WORKER=http://127.0.0.1:8787 CFMPV_E2E_MEDIA=/path/to/long-video.mp4 go test -v -run E2E ./client
```

</details>
