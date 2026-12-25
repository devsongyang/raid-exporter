# raid-exporter

Multi-vendor hardware RAID Prometheus exporter written in Go.

It auto-detects a read-only vendor CLI on the host (`perccli` preferred over `storcli`, then `arcconf`), normalizes controller / virtual-disk / physical-disk state, and exposes a single `raid_*` metric schema on port **9641**.

## Features

- Backends: Dell PERC (`perccli`), Broadcom MegaRAID (`storcli`), Microchip/Adaptec SmartPQI (`arcconf`)
- Unified metrics (`raid_*`) with `tool` label — not brand-prefixed metric names
- Cached scrapes (default min interval 45s) so slow CLIs do not block `/metrics`
- Command timeout (default 30s); failures set `raid_scrape_ok=0` without crashing
- **Read-only only** — mutating RAID subcommands are not present in the code path
- Does **not** bundle or redistribute vendor CLIs

## Metrics (summary)

| Metric | Meaning |
| --- | --- |
| `raid_scrape_ok{tool=}` | Last read-only query succeeded |
| `raid_controller_info` / `raid_controller_healthy` | Controller identity and health |
| `raid_controller_bbu_healthy` | Emitted only when a BBU/Cachevault is present |
| `raid_virtual_disk_{optimal,degraded,offline}` | Mutually exclusive VD state |
| `raid_physical_disk_info` | PD identity. Labels: `controller`, `enclosure`, `slot`, `media`, `state`, `model`, `serial`, `size`, `tool`. `model` and `serial` are empty when the CLI omits them. `size` is the vendor size string (`0 KB` stays `0 KB`). This is the disk, not `raid_controller_info`'s controller `model`. |
| `raid_physical_disk_size_bytes` | PD size in bytes (`controller`, `enclosure`, `slot`, `tool`). A vendor size of `0 KB` stays 0. |
| `raid_physical_disk_{online,failed,missing,rebuild}` | PD state. JBOD/UGood/hotspare count as online. UBUnsp and other unsupported, unusable, foreign, or shielded states count as failed. Msng counts as missing. |

## Build & run (binary)

```bash
go test ./...
CGO_ENABLED=0 go build -o raid-exporter ./cmd/raid-exporter
sudo ./raid-exporter --web.listen-address=0.0.0.0:9641
```

Useful flags / env:

| Flag | Env | Default |
| --- | --- | --- |
| `--web.listen-address` | `RAID_EXPORTER_LISTEN_ADDRESS` | `0.0.0.0:9641` |
| `--web.telemetry-path` | `RAID_EXPORTER_METRICS_PATH` | `/metrics` |
| `--perccli.path` | `RAID_EXPORTER_PERCCLI_PATH` | auto |
| `--storcli.path` | `RAID_EXPORTER_STORCLI_PATH` | auto |
| `--arcconf.path` | `RAID_EXPORTER_ARCCONF_PATH` | auto |
| `--collector.timeout` | `RAID_EXPORTER_TIMEOUT` | `30s` |
| `--collector.min-interval` | `RAID_EXPORTER_MIN_INTERVAL` | `45s` |

Health check: `GET /health` returns 200 even when `raid_scrape_ok=0`.

## systemd

```bash
sudo install -m 0755 raid-exporter /usr/local/bin/raid-exporter
sudo cp deploy/raid-exporter.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now raid-exporter
```

## Docker / GHCR

Image: `ghcr.io/devsongyang/raid-exporter` (private, same visibility as this repo)

**Where to find it in GitHub UI** (this is a container package, not a GitHub Release):

- Repo → right sidebar **Packages**, or  
  https://github.com/devsongyang/raid-exporter/pkgs/container/raid-exporter
- Profile → **Packages** tab: https://github.com/devsongyang?tab=packages

Tags published on each `main` push: `latest` and short git SHA (e.g. `b01d9dd`). Semver tags (`v1.0.0`) also publish `v1.0.0` / `1.0.0` / `1.0`.

Vendor tools are **not** in the image. Mount host CLIs:

```bash
# PAT needs read:packages (and write:packages to publish)
echo "$GHCR_TOKEN" | docker login ghcr.io -u devsongyang --password-stdin
docker pull ghcr.io/devsongyang/raid-exporter:latest
docker run --rm --network host --privileged \
  -v /opt/MegaRAID:/opt/MegaRAID:ro \
  -v /usr/sbin:/usr/sbin:ro \
  ghcr.io/devsongyang/raid-exporter:latest
```

See [`docker-compose.yml`](docker-compose.yml) for a compose example.

### CI/CD

- [`.github/workflows/ci.yml`](.github/workflows/ci.yml) — `go test`, `go build`, `docker build` on PR/`main`
- [`.github/workflows/release.yml`](.github/workflows/release.yml) — publish to GHCR on `main`, `v*` tags, or manual **Run workflow**

## Firewall (Prometheus scrape source only)

Allow the Prometheus scrape source (example: `192.0.2.10`) to port `9641` only when a host firewall is already enabled. Do not enable a firewall just for this. Replace `192.0.2.10` with your Prometheus server address.

```bash
# ufw
sudo ufw allow from 192.0.2.10 to any port 9641 proto tcp comment raid-exporter

# firewalld
sudo firewall-cmd --permanent --add-rich-rule='rule family="ipv4" source address="192.0.2.10" port protocol="tcp" port="9641" accept'
sudo firewall-cmd --reload
```

Do **not** edit `iptables` directly.

## Prometheus

- Scrape example: [`deploy/prometheus/scrape-raid-exporter.yml`](deploy/prometheus/scrape-raid-exporter.yml)
- Alert rules (`raid_*`): [`deploy/prometheus/hardware-raid.yml`](deploy/prometheus/hardware-raid.yml)

Physical-disk failed and missing alerts still fire on `== 1` (same `for` and severity). The expr multiplies by `raid_physical_disk_info` (always 1) and `group_left` copies `model`, `serial`, and `size` so Alertmanager can render them. The match is `on(instance, job, controller, enclosure, slot, tool)`. Many hosts share a controller, enclosure, slot, and tool, so leaving `instance` and `job` out makes the rule many-to-many and it fails to evaluate. The alert value is not `raid_physical_disk_size_bytes`, so a disk that reports `0 KB` still alerts and the annotation shows that vendor string.

```bash
promtool test rules deploy/prometheus/hardware-raid.test.yml
```

## Replace perccli textfile collector

After validating `/metrics` on a host:

1. Stop and disable `perccli-textfile.timer`
2. Remove or empty `/var/lib/node_exporter/textfile/perccli.prom`
3. Install this exporter (systemd or container) on `:9641`
4. Point Prometheus at the scrape job above and load the updated alert rules

If node_exporter is managed by another orchestrator, leave that deployment unchanged and only remove the RAID textfile pieces.

## Fixture tests (no real array)

```bash
go test ./...
```

Fixtures under `testdata/` cover:

- perccli Optimal RAID1 + BBU
- perccli JBOD + UGood + hotspare (must be `online=1`, `failed=0`)
- perccli RAID1 degraded with a UBUnsp member (size 0, model, serial from the drive detail block), plus UGUnsp/Msng/Frgn/shielded siblings; a missing disk keeps its PD LIST model and an empty serial; UGood (including DG=`F`), JBOD, and hot spares stay online
- storcli degraded/offline VD and failed/missing/rebuild PD, including model and serial when the CLI JSON has them
- arcconf optimal (no disk model/serial) and degraded/failed/missing samples with model and serial
- no-backend scrape (`raid_scrape_ok{tool="none"} 0`)

## State mapping (high level)

**Virtual disk:** `Optl/Optimal/Okay` → optimal; `Dgrd/Pdgd/Degraded/Rebuilding` → degraded; `OfLn/Offln/Offline/Failed` → offline. Unknown ≠ optimal.

**Physical disk:** `Onln/Online/Ready`, `JBOD/UGood` (including a foreign DG flag on UGood), hotspare → online; `Rbld/Rebuild` → online+rebuild; `Failed/UBad/Offln` → failed. perccli bad, unsupported, foreign, and unusable states also count as failed: `UBUnsp` (UBad Unsupported), `UGUnsp` (UGood Unsupported), `Unusable`, `Frgn`/`Foreign`, and shielded `UGShld`/`CFShld`/`HSPShld`/`CBShld`. `Miss`/`Msng`/`Missing` → missing. `Cpybck` (copyback) and `Sntze` (sanitize) are transitional and are not failed. Unknown is not guessed as failed. A single-letter `F` is the DG-column foreign flag, not a physical-disk state, and is left unclassified.

**Disk model and serial** come from the physical disk, not the controller:

- perccli and storcli (`/cALL show all J`): model is the PD LIST `Model` field. Serial is not on PD LIST. When the same JSON includes `Drive /cX/eY/sZ - Detailed Information` → `Device attributes`, `SN` fills serial and a longer `Model Number` replaces a truncated PD LIST model. Otherwise serial is empty. The controller Basics model and serial are not used.
- arcconf (`GETCONFIG <id> AL`): physical device `Model` and `Serial number`.

An empty model or serial is an empty label. The series is still exported. A vendor size of `0 KB` / `0 MB` stays 0 bytes and is not replaced by a detailed raw size.

## License

MIT. See [`LICENSE`](LICENSE).
