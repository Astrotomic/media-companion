# Media Companion

A small, configurable Go CLI that builds JSON media catalogs from [TMDB](https://www.themoviedb.org/). Designed for scheduled, unattended runs and for consuming the resulting lists in media-server integrations such as Emby.

Media Companion combines generic data sources to build any kind of catalog:

- **Streaming catalogs:** discover movies and TV shows by watch provider, TV network, and production company, optionally across every TMDB-supported watch region.
- **Curated catalogs (franchises, seasonal lists, and more):** expand TMDB movie collections and include individual movies or TV series by TMDB ID.

The program produces static JSON files. It does **not** run a web server, require a database, push to Git, or enrich results with IMDb IDs.

> [!IMPORTANT]
> Streaming catalogs configured with `strategy: append` are **historical unions**, not accurate snapshots of what a provider offers today. TMDB watch availability is region-dependent and may be incomplete. The bundled Marvel config is a starting point, not a fully verified franchise inventory.

## Requirements

- Go **1.23.2+** (as declared in `go.mod`)
- A [TMDB API Read Access Token](https://www.themoviedb.org/settings/api) (v4-style bearer token, used against TMDB API v3 endpoints)
- Internet access to `api.themoviedb.org`

The only third-party Go module is `gopkg.in/yaml.v3`.

## Getting started

```bash
git clone https://github.com/Astrotomic/media-companion.git
cd media-companion

go mod download
export TMDB_API_TOKEN='YOUR_TMDB_API_READ_ACCESS_TOKEN'

# List configured catalogs without making API requests:
go run . --list

# Start with one small, selected catalog:
go run . --once --lists marvel
```

You can also compile a binary:

```bash
go build -o media-companion .
./media-companion --once --lists marvel
```

`TMDB_API_TOKEN` is read from the environment, **not** from `config.yaml`. Keep it out of source control and shell history.

## Release binaries

[GitHub Releases](https://github.com/Astrotomic/media-companion/releases) provides standalone Linux AMD64 and ARM64 executables, SHA-256 checksums, and the matching example configuration. Go is not required on the deployment host.

For Linux AMD64, download the assets and verify the binary:

```bash
wget https://github.com/Astrotomic/media-companion/releases/latest/download/media-companion-linux-amd64
wget https://github.com/Astrotomic/media-companion/releases/latest/download/checksums.txt
sha256sum --ignore-missing -c checksums.txt
chmod +x media-companion-linux-amd64
```

Use the ARM64 asset instead on ARM64 hosts. Keep your existing configuration and data when upgrading. A self-contained deployment can use `/var/lib/media-companion/` for the executable, configuration and environment file, with Caddy serving only its `data/` subdirectory.

The build workflow runs on pushes, pull requests and manual dispatch. Successful builds on main publish the version in `VERSION` if its release does not already exist. Bump that file to publish a new version.

## Commands

| Command | Behavior |
| --- | --- |
| `go run . --list` | Print available catalog keys; no TMDB requests and no token required. |
| `go run . --once --lists marvel` | Update only `marvel`; leaves other output files untouched. |
| `go run . --once --lists marvel,disney` | Update the selected catalogs in alphabetical order. |
| `go run . --once` | Update **all** configured catalogs, including potentially expensive streaming scans. |
| `go run . --once --plain` | Use plain logs instead of the interactive terminal dashboard. |
| `go run . --once --config /path/to/config.yaml` | Load an alternate configuration. |
| `NO_COLOR=1 go run . --once --lists marvel` | Retain the interactive display but disable ANSI colors. |

Unknown keys passed to `--lists` fail before TMDB requests begin. The `--once` flag is required for execution; there is no daemon mode. Use `--list` to see valid keys before choosing a selection.

**Important:** The default is **all catalogs**. To avoid a worldwide Netflix scan, pass `--lists`.

## Configuration

The checked-in [`config.yaml`](config.yaml) contains the actual catalog definitions and TMDB IDs. Simplified example:

```yaml
workers: 12
requests_per_second: 35

lists:
  netflix:
    output: data/netflix.json
    strategy: append
    sources:
      - types: [movie, tv]
        regions: all
        params:
          with_watch_providers: "8"
          with_watch_monetization_types: "flatrate|free|ads"
      - types: [tv]
        params:
          with_networks: "213"

  marvel:
    output: data/franchises/marvel.json
    strategy: replace
    collections:
      - 86311 # Avengers collection (verify ID against TMDB)
    movies:
      - 1724  # The Incredible Hulk
    tv:
      - 84958 # Loki
```

Each key under `lists` names a catalog. All four source mechanisms may be combined within the same catalog.

| Field | Meaning |
| --- | --- |
| `workers` | Number of concurrent jobs (accepted range: 1–64). |
| `requests_per_second` | Global API request pacing, shared by workers (accepted range: 1–40). |
| `lists.<key>.output` | Output JSON path, resolved relative to the **configuration file's directory**. |
| `lists.<key>.strategy` | `append` or `replace`. |
| `sources[].types` | Discover media types: `movie`, `tv`. |
| `sources[].regions` | `all` expands one Discover job per TMDB-supported watch region. |
| `sources[].params` | Query parameters forwarded to TMDB Discover, e.g. `with_watch_providers`, `with_networks`, `with_companies`, `watch_region`. |
| `collections` | TMDB collection IDs; their `parts` are added as movies. |
| `movies` | Individual TMDB movie IDs. |
| `tv` | Individual TMDB TV-series IDs. |

Use `regions: all` for watch-provider queries. Without it, a source with `with_watch_providers` must specify `watch_region` in `params`:

```yaml
sources:
  - types: [movie, tv]
    params:
      watch_region: DE
      with_watch_providers: "8"
      with_watch_monetization_types: "flatrate"
```

This is useful for targeted tests. To test a single region, **remove** `regions: all` instead of leaving both configured.

### Append versus replace

- **`append`** loads an existing output file, merges discovered items by `media_type:tmdb_id`, and preserves older items even if they are no longer in current search results. Useful for intentionally historical catalogs.
- **`replace`** loads the previous file to count existing entries, then builds a fresh result set. Removed IDs disappear on a successful run. Recommended for curated franchise lists.

If a selected catalog encounters a fatal request error, the run exits rather than writing a partial replacement for that catalog. Catalogs completed earlier in the same run may already have been written.

Results are deduplicated and sorted by media type and TMDB ID. Files are written through a temporary file and an atomic rename; if the JSON is unchanged, it is not rewritten.

## Output format

Each generated file contains a JSON array, with one entry per movie or series:

```json
[
  {
    "tmdb_id": "1724",
    "media_type": "movie",
    "title": "The Incredible Hulk"
  },
  {
    "tmdb_id": "84958",
    "media_type": "tv",
    "title": "Loki"
  }
]
```

`tmdb_id` is a **string** and `media_type` is `movie` or `tv`. The `title` field comes from TMDB and may be omitted if unavailable. The CLI writes files only; serve the `data/` directory separately via a static web server if HTTP access is needed.

## Scanning and performance

Discover is paginated. To work around TMDB's 500-page Discover limit, large date ranges are recursively split into smaller release-date / first-air-date windows. Individual pages within a job are fetched sequentially; multiple jobs run concurrently. **Entries without a qualifying date can be missed** by date-constrained Discover scans.

The rate limiter is process-wide. The current default configuration uses 12 workers and 35 requests/s. Requests are retried for HTTP 429 and server errors with exponential delays, respecting numeric `Retry-After` headers. A 429 still indicates that the service is asking clients to slow down; consider lowering `requests_per_second` if it becomes frequent.

Large, worldwide provider catalogs can require tens of thousands of requests. A repeated run currently **rescans** Discover; `append` does not mean incremental fetching. There is no HTTP response cache or TMDB Changes API integration.

### Terminal and logging

On an interactive terminal, Media Companion renders a Nord-inspired, truecolor dashboard showing completed catalogs, active workers, progress bars, current and average request rates, latency, retries and HTTP 429 responses.

- `--plain`: disable the live display.
- `NO_COLOR=1`: disable colors without disabling the dashboard.
- Redirected output and systemd services use plain logging automatically.

The dashboard assumes adequate terminal width and height; small terminals can wrap lines.

To serve generated catalogs through Caddy, point the document root at the `data/` directory, **not** the application directory. For the planned `/var/lib/media-companion` deployment:

```caddyfile
media-companion.bambus.cc {
    root * /var/lib/media-companion/data
    encode zstd gzip
    file_server
}
```

This publishes catalog URLs such as `https://media-companion.bambus.cc/franchises/marvel.json`. Make sure the Caddy process can traverse the parent directory and read the generated files. The domain and TLS endpoint must be configured separately; the Go application only writes files.

## Running on a schedule

Build the binary and use a cron job or systemd timer. For example, a systemd oneshot service:

```ini
[Unit]
Description=Media Companion catalog refresh
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
User=media-companion
WorkingDirectory=/opt/media-companion
EnvironmentFile=/etc/media-companion.env
ExecStart=/opt/media-companion/media-companion --once --plain --config /opt/media-companion/config.yaml
```

A corresponding timer could run it daily:

```ini
[Unit]
Description=Refresh Media Companion catalogs daily

[Timer]
OnCalendar=daily
Persistent=true
Unit=media-companion.service

[Install]
WantedBy=timers.target
```

These are **examples**, not files installed by this repository. Create a dedicated service user, grant write permission to the output directory, and store `TMDB_API_TOKEN=...` in the protected environment file (`chmod 600 /etc/media-companion.env`). Use `--lists` on `ExecStart` to schedule only selected catalogs. Run only one instance against the same output directory at a time.

## Files and repository hygiene

- `main.go`: CLI entry point and process lifecycle
- `config.go`: YAML configuration, validation, and catalog selection
- `tmdb.go`: HTTP client, request pacing, and retries
- `sources.go`: Discover pagination, collection expansion, and individual media lookup
- `catalog.go`: catalog orchestration, deduplication, and atomic JSON output
- `progress.go`: terminal dashboard and metrics
- Configuration: `config.yaml`
- Dependencies: `go.mod` (and `go.sum` when generated)
- Generated output: `data/` (ignored by Git)
- Build artifacts and local token files: ignored by Git

`.gitignore` does not remove files already tracked by Git. The generated JSON catalogs should be published and retained only when consistent with the relevant data-provider terms.

## Limitations

- No IMDb-ID enrichment.
- No incremental Discover or HTTP caching.
- No built-in HTTP server, Git push, or daemon.
- No automatic franchise inference: new spin-offs or standalone titles require changes to the curated IDs.
- TMDB collections represent movie groupings, not complete cross-media franchises.
- Generated lists are not guaranteed complete or accurate for every region or date.
- Bundled provider, network, company, and franchise IDs should be independently verified against current TMDB data.

## Data attribution and license

This application uses data from [The Movie Database (TMDB)](https://www.themoviedb.org/) and TMDB's watch-provider information, which is supplied by [JustWatch](https://www.justwatch.com/). It is not endorsed or certified by TMDB or JustWatch. Follow their applicable API, attribution, caching, and redistribution terms before publishing generated catalogs.

The source code is distributed under the repository's [LICENSE](LICENSE).

## IMDb enrichment

Run `./media-companion --enrich-imdb` after generating catalogs, optionally with `--lists amazon,marvel`. Existing configured JSON outputs are processed sequentially using the configured workers and request rate. The shared `imdb-cache.json` beside the config stores movie and TV mappings separately, including null for successful lookups without an IMDb ID. Failed requests are not cached. Use `--enrich-imdb --refresh-missing-imdb` to retry negative entries. Normal catalog generation preserves known IMDb IDs. The cache and catalog files are written atomically. Do not run generation and enrichment concurrently. The service user needs write access to the config directory for the cache (atomic rename).

IMDb enrichment uses the same live dashboard as catalog generation (`--plain` for periodic logs). Cache and catalog directory permissions are checked before requests; a failed cache checkpoint cancels the worker pool immediately.
