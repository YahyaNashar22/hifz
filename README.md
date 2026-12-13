# Hifz — our Quran circle

A small shared Quran memorization tracker written in Go with SQLite. No accounts, no frontend build, no external APIs or fonts. One executable contains the whole website.

- Add people and track any of the 114 surahs using English or Arabic names.
- Mark surahs **upcoming**, **memorizing**, or **memorized**.
- Set optional target dates and notes; view overdue, today's, and upcoming targets.
- See automatic added, started, completed, and last-updated timestamps for each entry.
- Filter by person, status, or search. Activity shows the latest 200 changes across the circle; older events stay in SQLite.
- Shared data refreshes every 30 seconds while the tab is visible. Conflicting surah edits are rejected with a refresh message.
- Export a JSON snapshot from the desktop sidebar. Use SQLite backups below for a restorable backup.
- Responsive layout for phones, tablets, and desktop. No sample people or progress is inserted.

This is an open shared notebook: **anyone who can reach the website can read, change, and delete its contents**. This is intentional; there is no authentication.

## Run locally

Install [Go 1.26 or newer](https://go.dev/doc/install), then in the project directory:

```sh
go mod download
go run .
```

Open **http://localhost:8080**. The app creates `data/hifz.db` automatically. Add a person, add a surah, and begin your plan.

Configuration uses environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8080` | HTTP listen address |
| `DB_PATH` | `data/hifz.db` | SQLite file path |

On Linux/macOS, to share on your local network:

```sh
ADDR=0.0.0.0:8080 go run .
```

On Windows PowerShell:

```powershell
$env:ADDR = '0.0.0.0:8080'
go run .
```

Open `http://YOUR-COMPUTER-LAN-IP:8080` on a phone on the same network. Allow the port on your private-network firewall if necessary.

## Deploy on Ubuntu / Debian

Use a single compiled binary, systemd to keep it running, and Caddy for HTTPS. There is no need to install Go or SQLite on the server to run the app. The `sqlite3` command is only used for backups.

These steps assume you have SSH access with sudo and a domain such as `hifz.example.com`. Replace `YOUR_SERVER_IP`, `YOUR_SSH_USER`, and `hifz.example.com` with your real values. The commands clearly distinguish your computer from the server.

### 1. Build on your computer

From this project directory, on Linux/macOS:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o bin/hifz .
```

Or on Windows PowerShell:

```powershell
$env:CGO_ENABLED = '0'
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
go build -trimpath -ldflags='-s -w' -o bin/hifz .
Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
```

Most VPS servers use `amd64`. If your server uses ARM (for example an ARM VPS or a 64-bit Raspberry Pi), build with `GOARCH=arm64` instead. Run `uname -m` on the server to check: `x86_64` means `amd64`, `aarch64` means `arm64`.

The executable embeds the HTML, CSS, JavaScript, and all surah names. You only upload the executable and the two deployment configuration files.

### 2. Upload from your computer

```sh
ssh YOUR_SSH_USER@YOUR_SERVER_IP "mkdir -p ~/hifz-upload"
scp bin/hifz deploy/hifz.service deploy/Caddyfile YOUR_SSH_USER@YOUR_SERVER_IP:~/hifz-upload/
ssh YOUR_SSH_USER@YOUR_SERVER_IP
```

### 3. Install the app on the server

Run these in your SSH session. The user command creates a dedicated service user if it doesn't exist:

```sh
id hifz >/dev/null 2>&1 || sudo useradd --system --user-group --home-dir /var/lib/hifz --shell /usr/sbin/nologin hifz
sudo install -d -m 755 /opt/hifz
sudo install -m 755 ~/hifz-upload/hifz /opt/hifz/hifz
sudo install -m 644 ~/hifz-upload/hifz.service /etc/systemd/system/hifz.service
sudo systemctl daemon-reload
sudo systemctl enable --now hifz
curl --fail http://127.0.0.1:8080/healthz
```

You should see `{"status":"ok"}`. systemd creates `/var/lib/hifz` and the app stores its database at **`/var/lib/hifz/hifz.db`**. It starts on reboot and restarts after a crash. The app listens on loopback so Caddy is the public entry point.

If the health check fails:

```sh
sudo systemctl status hifz --no-pager
sudo journalctl -u hifz -n 50 --no-pager
```

### 4. Point your domain at the server

In your DNS provider, add an **A record** for your chosen hostname pointing to your server's public IPv4 address. Only add an AAAA record if IPv6 is working on your server too. Wait until DNS resolves correctly.

Allow TCP ports **80 and 443** in your cloud firewall. If you already use UFW, allow them there too:

```sh
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
```

Keep your existing SSH access rule. No public rule for port 8080 is needed.

### 5. Install Caddy and enable HTTPS

If Caddy is not already installed, use its [official Debian/Ubuntu installation instructions](https://caddyserver.com/docs/install#debian-ubuntu-raspbian):

```sh
sudo apt update
sudo apt install -y debian-keyring debian-archive-keyring apt-transport-https curl gnupg
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' | sudo tee /etc/apt/sources.list.d/caddy-stable.list
sudo chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg
sudo chmod o+r /etc/apt/sources.list.d/caddy-stable.list
sudo apt update
sudo apt install -y caddy
```

Open the Caddy configuration:

```sh
sudo nano /etc/caddy/Caddyfile
```

Add this block, replacing the hostname with yours. On a fresh Caddy installation you can replace its default welcome-site block. If you already host sites, keep their blocks and add this one alongside them:

```caddyfile
hifz.example.com {
    encode gzip
    reverse_proxy 127.0.0.1:8080
}
```

Validate and reload:

```sh
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl enable --now caddy
sudo systemctl reload caddy
```

Open **https://hifz.example.com** on your phone or computer. Caddy obtains and renews the TLS certificate automatically when DNS is correct and ports 80/443 are reachable. See [Caddy's reverse proxy guide](https://caddyserver.com/docs/quick-starts/reverse-proxy).

If you already use Nginx or Apache on ports 80/443, add a reverse proxy there instead of running a second web server on those ports. Its upstream is `http://127.0.0.1:8080`; preserve the original `Host` header. The app needs no other configuration changes.

## Back up your progress

Install the backup CLI once on the server:

```sh
sudo apt install -y sqlite3
```

Create a consistent backup while the app is running:

```sh
sudo install -d -m 700 /var/backups/hifz
sudo sqlite3 /var/lib/hifz/hifz.db ".backup '/var/backups/hifz/hifz-$(date +%F-%H%M%S).db'"
sudo chmod 600 /var/backups/hifz/*.db
```

Copy backups off the server regularly. SQLite uses WAL mode; use `.backup` as above rather than copying only the live `.db` file, because recent changes can be in its `-wal` file. The UI JSON export is readable data for your own use; this version has no JSON import.

To restore a backup, first stop the app. This replaces the current data, so take a backup first if you need it. Replace the example backup filename:

```sh
sudo systemctl stop hifz
sudo rm -f /var/lib/hifz/hifz.db-wal /var/lib/hifz/hifz.db-shm
sudo install -o hifz -g hifz -m 600 /var/backups/hifz/hifz-YYYY-MM-DD-HHMMSS.db /var/lib/hifz/hifz.db
sudo systemctl start hifz
```

## Update the app

Build a new binary on your computer with the same command as above and upload it as `~/hifz-upload/hifz`. Then, on the server:

```sh
sudo systemctl stop hifz
sudo install -m 755 ~/hifz-upload/hifz /opt/hifz/hifz
sudo systemctl start hifz
curl --fail http://127.0.0.1:8080/healthz
```

Your database stays in `/var/lib/hifz` and survives replacing the executable.

## Development and layout

```sh
go test ./...
go vet ./...
go build -o bin/hifz .
```

| File | Purpose |
| --- | --- |
| `main.go` | HTTP server, JSON endpoints, SQLite schema, surah catalog |
| `web/index.html` | Embedded page and forms |
| `web/style.css` | Responsive green-and-gold design |
| `web/app.js` | Filtering, forms, schedule, activity, shared refresh |
| `main_test.go` | Database persistence, status transitions, validation, shared edit conflicts |
| `deploy/hifz.service` | systemd service for Ubuntu/Debian |
| `deploy/Caddyfile` | HTTPS reverse proxy example |

Go's standard HTTP library handles the web server. The only direct module dependency is the [pure-Go SQLite driver](https://pkg.go.dev/modernc.org/sqlite), so cross-compilation does not need a C compiler. Dependency versions are pinned in `go.mod` and `go.sum`.

Timestamps are stored in UTC and displayed in each visitor's local time zone. Target dates are calendar dates, independent of time zone. A surah's original start time is kept if its status changes; moving it away from memorized clears its current completion time, while previous transitions remain in Activity. Entries added directly as memorized get a completion time without an invented start time. No ayah-by-ayah tracking, notifications, recurring lessons, or automatic revision scheduling is included.
