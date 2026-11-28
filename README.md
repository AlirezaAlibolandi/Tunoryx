<p align="center">
  <img src="assets/branding/header.png" alt="Tunoryx — Adaptive Proxy Engine" width="100%" />
</p>

<h1 align="center">Tunoryx</h1>
<p align="center">Adaptive proxy engine for local networks and self-hosted servers.</p>
<p align="center"><strong>English</strong> · <a href="README.fa.md">فارسی</a></p>

Tunoryx collects proxy subscriptions, verifies outbound connectivity and observed exit IPs, and turns healthy configurations into a managed HTTP/SOCKS5 proxy gateway. It runs a built-in sing-box engine and provides a web dashboard for managing subscriptions, routing, connected clients, and network resources — all on your own server.

## Features

| Feature | Description |
| --- | --- |
| Subscription management | Import HTTPS subscriptions, individual proxy links, Base64 feeds, supported Clash YAML and sing-box JSON configurations. Track refresh and check progress per source. |
| Adaptive health checks | Verify exit IPs, latency, connectivity and sampled download speed; retry failed configurations with backoff and quarantine. |
| Persistent proxy health | Restore recent healthy exits after a restart while revalidating them in the background. Exclusive routing and reservations require fresh validation. |
| Flexible routing | Choose from 11 routing policies, create routing profiles and destination rules, and configure per-IP sharing limits and exit reservations. |
| Mixed proxy gateway | Serve HTTP, HTTPS CONNECT and SOCKS5 TCP connections through one port; configure additional listeners and authentication policies. |
| Client management | Automatically identify clients by incoming IP; inspect live connections, traffic history, upload/download rates and used exit IPs. |
| Access controls | Approve or block clients, define CIDR groups, assign routing profiles, set connection limits, bandwidth limits, daily/monthly quotas and expiry dates. |
| Resource governor | Adjust background checking concurrency, bandwidth budgets and outbound cache settings to prioritize user traffic. |
| Network access | Configure bind addresses and ports; display actual compatible host IPs for LAN clients instead of wildcard addresses. |
| Bilingual dashboard | English and Persian (RTL), Persian calendar in the Persian interface, sortable tables, live metrics, contextual help and network diagnostics. |
| Local persistence | SQLite for configurations and local state files for settings, health checkpoints and client usage. No separate database service is required. |

### Routing policies

Smart Balanced (default), Sticky Client, Strict Unique, Fastest, Round Robin, Shared, Lowest Latency, Most Reliable, Least Connections, Random and Weighted Random.

Strict Unique assigns an observed exit IP exclusively to one active connection. Sticky Client prefers the same exit IP for the same incoming client. Shared policies allow multiple connections up to the configured per-IP limit. Existing TCP connections retain their selected outbound.

### Supported inputs and scope

- Share links: HTTP/HTTPS, SOCKS5, VLESS, Trojan and supported VMess and Shadowsocks variants.
- sing-box JSON: supported subsets of HTTP, SOCKS, VLESS, VMess, Trojan, Shadowsocks, Hysteria, Hysteria2 and TUIC outbounds.
- Clash YAML: supported subsets of proxy definitions, not arbitrary Clash configurations.
- SOCKS5 inbound supports TCP CONNECT, not UDP ASSOCIATE. DNS is resolved on the host; DNS through the tunnel is not implemented. Exit IP uniqueness is based on the latest observed probe result, not a guarantee that every upstream destination sees that IP.
- Clients are identified by the incoming IP, so NAT or DHCP can affect identity. Group quotas apply per member, not as one shared group budget.

## Run with Docker

Docker Compose is the recommended source-based deployment on a Linux server. The Dockerfile uses a multi-stage build, cached Go dependencies, a non-root runtime and the system SQLite library. Host networking preserves client IP visibility on Linux.

From the repository root:

```bash
docker compose up -d --build
docker compose logs -f tunoryx
```

The dashboard listens on `http://127.0.0.1:9090` by default, and the mixed proxy listens on `127.0.0.1:7890`. These addresses are local to the server. See **LAN access** below for access from another device.

To set the dashboard host and port, copy `example.env` to `.env` next to `compose.yaml`:

```bash
cp example.env .env
```

Edit `.env` as needed. The example contains:

```dotenv
DASHBOARD_HOST=127.0.0.1
DASHBOARD_PORT=9090
```

```bash
docker compose up -d
```

Docker and Compose default to `DASHBOARD_HOST=127.0.0.1` and `DASHBOARD_PORT=9090`. Set `DASHBOARD_HOST=0.0.0.0` to allow IPv4 LAN access. Non-empty environment variables override startup bind flags, saved dashboard settings and YAML values for the corresponding dashboard field. Managed fields are read-only in the dashboard. Proxy settings remain independently configurable. For direct execution without these variables, existing flags and saved settings still apply.

For the first-run setup, read the one-time setup code from the server:

```bash
docker compose exec tunoryx cat /app/data/setup-code
```

To stop or update the service:

```bash
docker compose down
docker compose up -d --build
```

The named volume `tunoryx-data` preserves settings and usage across container replacement. Do not use `docker compose down -v` unless you intend to delete the stored data.

## Run manually

### Build from source

Requirements: Go 1.26 or newer, internet access for Go dependencies and the Vazirmatn font on the first build, and the system SQLite library. Linux also needs system CA certificates. The build scripts obtain the font and embed the dashboard into the executable.

**Linux (Debian / Ubuntu)**

```bash
sudo apt-get update
sudo apt-get install -y libsqlite3-0 ca-certificates curl
sh scripts/build.sh
./tunoryx serve
```

**Windows (PowerShell)**

```powershell
.\scripts\build.bat
.\tunoryx.exe serve
```

Windows uses the system `winsqlite3.dll`. On macOS, use `sh scripts/build.sh` and `./tunoryx serve` with the system SQLite library.

If you already have a compiled executable, skip the build step and run it from the extracted package directory containing `configs/`. Go is not needed at runtime.

To override the dashboard host and port for direct execution:

```bash
DASHBOARD_HOST=0.0.0.0 DASHBOARD_PORT=8080 ./tunoryx serve
```

```powershell
$env:DASHBOARD_HOST = "0.0.0.0"
$env:DASHBOARD_PORT = "8080"
.\tunoryx.exe serve
```

### Sign in and add subscriptions

1. Open the dashboard using the server's actual accessible address and configured port.
2. On the first launch, choose your administrator username and password (at least 6 characters; a longer, unique password is recommended) and enter the one-time code. Read `data/setup-code` on the server using `cat data/setup-code` on Linux or `Get-Content data/setup-code` in PowerShell. Docker users can use the command above. The code is invalidated after setup and regenerated on a restart before setup. Subsequent visits use your chosen credentials.
3. In **Subscriptions**, add your HTTPS subscription URL. No default subscription is bundled.
4. Wait for healthy, available exit IPs. Review source progress and unsupported configurations in the dashboard.
5. Configure your application using one of the proxy connection addresses displayed on the home page. Change proxy credentials separately in **Settings → Proxy access** if needed.

The proxy credentials are independent. On a new installation, proxy authentication is enabled with username `tunoryx` and a separate random password. Set your own proxy credentials in **Settings → Proxy access** before connecting. Existing installations retain their proxy settings (including legacy proxy credentials). Upgrading requires creating the administrator account once; the old dashboard token is no longer accepted. Protect the data directory, including `admin.json` (Argon2id password hash) and `cli-token` (local CLI credential). Never commit these files or publish private subscription URLs.

### Reset the administrator account

Run the command on the server while Tunoryx is running, using the same configuration, bind options and `DASHBOARD_HOST` / `DASHBOARD_PORT` as the running service. This revokes dashboard sessions, removes the old administrator account and generates a new setup code. Proxy settings and usage data are preserved.

```bash
./tunoryx reset-admin
docker compose exec tunoryx tunoryx reset-admin
```

On Windows, run `.\tunoryx.exe reset-admin`. Open the dashboard and repeat first-run setup with the new code.

### LAN access

For Docker dashboard access from the LAN, set `DASHBOARD_HOST=0.0.0.0` in `.env` and run `docker compose up -d`. For proxy access, edit the proxy bind settings in `configs/default.yaml` before the first start or use **Settings → Network access** and restart the service after saving. Saved network settings take precedence over YAML unless overridden by environment variables or startup flags.

```yaml
mixed_host: 0.0.0.0
mixed_port: 7890
```

For direct execution without `DASHBOARD_HOST`, bind both services or override them individually:

```bash
./tunoryx serve --bind 0.0.0.0
```

```powershell
.\tunoryx.exe serve --bind 0.0.0.0
```

`0.0.0.0` is a listen address, not a client connection address. Use the actual LAN IP of the server (for example, `192.168.1.20`) and the configured ports. Keep the dashboard on loopback if remote management is unnecessary. Restrict inbound access with a firewall; dashboard HTTP is not encrypted and must not be exposed directly to untrusted networks.

### Test the proxy

From a client on the network, replace the sample IP and port with the address shown by your dashboard. With proxy authentication enabled, curl prompts for the configured proxy password:

```bash
curl --proxy http://192.168.1.20:7890 --proxy-user tunoryx https://api.ipify.org
curl --proxy socks5h://192.168.1.20:7890 --proxy-user tunoryx https://api.ipify.org
```

On Windows, use `curl.exe` instead of `curl`. If proxy authentication is explicitly disabled, omit `--proxy-user tunoryx`; unauthenticated access is restricted to loopback and private IP clients. Dashboard authentication remains mandatory.

### Maintenance

Keep the `data/` directory or Docker data volume when upgrading. It holds proxy configurations, credentials, saved health, and client traffic records. Back it up securely. If a saved bind setting makes the dashboard inaccessible, direct execution supports `--ignore-network-settings --bind 127.0.0.1` for local recovery; unset `DASHBOARD_HOST` first; `DASHBOARD_PORT` still applies.

To inspect status or import a local subscription file while the server is running:

```bash
./tunoryx status
./tunoryx import ./subscription.txt
```

For development, install the font using `sh scripts/install-font.sh`, then run `go test -tags with_utls -race ./...`. Use `sh scripts/build.sh --all` or `scripts\build.bat -All` for cross-platform builds.

Third-party license notices are in [licenses/](licenses/).
