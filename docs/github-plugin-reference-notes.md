# GitHub plugin reference notes for raid-exporter

This note captures a few useful findings gathered directly with the GitHub plugin while planning the Go implementation of `raid-exporter`.

## Why this was useful here

The GitHub plugin let us inspect relevant public RAID exporters without cloning them first, so we could quickly compare:

- runtime model choices
- metric naming strategies
- deployment patterns
- pitfalls to avoid for our multi-vendor requirements

## Repositories reviewed

### 1. `fsj00/storcli_exporter`

Repo: <https://github.com/fsj00/storcli_exporter>

Useful takeaways:

- Confirms the common standalone exporter shape for StorCLI/PercCLI:
  - dedicated HTTP server
  - configurable listen address and metrics path
  - explicit CLI path override
- Shows why we should not reuse vendor-prefixed external metrics:
  - it exposes `storcli_*` metrics such as `storcli_virtual_drive_status`
  - our requirements explicitly need vendor-neutral `raid_*` metrics instead
- Its sample output demonstrates raw states we must normalize, including:
  - `Optl`
  - `Dgrd`
  - `Msng`
  - `Onln`
  - `UBad`

Implication for this workspace:

- Keep the standalone server model.
- Reuse the idea of path overrides and scrape endpoint flags.
- Avoid copying its metric contract because our requirements need a normalized cross-vendor schema.

### 2. `DisasteR/hwraid_exporter`

Repo: <https://github.com/DisasteR/hwraid_exporter>

Useful takeaways:

- Strong separation between:
  - discovery
  - collection loop
  - cached snapshot served to `/metrics`
- Explicitly decouples hardware reads from scrape requests.
- Documents a shared metrics vocabulary across backends, which aligns well with our requirement to expose unified `raid_*` metrics.
- Emphasizes partial-failure tolerance:
  - one controller can fail without blocking the whole exporter
  - stale snapshot serving is a valid design

Implication for this workspace:

- Implement a background or interval-gated collection model instead of making every `/metrics` request wait for a live CLI execution.
- Build around a normalized internal model first, then render Prometheus metrics from that model.
- Preserve per-controller failure isolation.

### 3. `ithilbor/xiraid_exporter`

Repo: <https://github.com/ithilbor/xiraid_exporter>

Useful takeaways:

- Uses pluggable collectors and ships practical deployment assets:
  - systemd service example
  - Prometheus alert rules
  - README usage examples
- Reinforces that a production-friendly exporter should ship operational artifacts, not just code.

Implication for this workspace:

- Our deliverable should include:
  - systemd unit
  - alert rules
  - scrape config example
  - fixture-driven tests
  - README with deployment and migration guidance

### 4. `sentiweb/megaraid-exporter`

Repo: <https://github.com/sentiweb/megaraid-exporter>

Useful takeaways:

- Minimal CLI-driven exporter confirms the baseline approach is simple:
  - take a CLI path
  - expose metrics over HTTP
- The README is intentionally small, which is a contrast with our requirements.

Implication for this workspace:

- We can keep the binary simple.
- But documentation must be significantly stronger than this minimal example because our project has multi-vendor behavior, migration steps, and strict read-only constraints.

## Design decisions reinforced by the GitHub survey

The survey makes the following choices look correct for this repository:

1. **Use a unified internal model**
   - Controllers, virtual disks, and physical disks should be normalized first.
   - Backends should only translate vendor output into that model.

2. **Serve vendor-neutral metrics**
   - External metrics should be `raid_*`.
   - Backend identity belongs in labels like `tool`, not metric names.

3. **Cache collection results**
   - CLI tools can be slow.
   - `/metrics` should return the latest cached snapshot within a minimum interval.

4. **Make backend execution explicit and safe**
   - Only allow fixed read-only command templates.
   - Do not expose a generic “run arbitrary vendor command” path.

5. **Ship operations-ready assets**
   - systemd unit
   - Prometheus rule file
   - scrape config example
   - fixture-based tests

## Concrete state strings observed via references

From the reviewed StorCLI-oriented references, the following raw values are definitely worth covering in our state mapper:

- Virtual disk states:
  - `Optl`
  - `Dgrd`
  - `Optimal`
  - `Degraded`
  - `Offline`

- Physical disk states:
  - `Onln`
  - `UBad`
  - `Msng`
  - `JBOD`
  - `UGood`
  - `GHS`
  - `DHS`
  - `Rbld`

These match the normalization rules already required by our spec and are good seed values for table-driven tests.

## Bottom line

Using the GitHub plugin was valuable in this workspace because it let us validate the exporter shape and collect implementation patterns from nearby projects before writing any code. The result is a clearer local design target for:

- normalized `raid_*` metrics
- cached read-only collection
- multi-backend architecture
- strong deployment/test documentation
