# Media catalog

Go 1.23+, `go mod tidy`, then `TMDB_API_TOKEN=... go run . --once`.
Output: data/netflix.json. Use `--config path/to/config.yaml` to select another config.
For a quick smoke test replace `regions: all` with `watch_region: DE` inside params (remove regions).
All regions are queried separately; large results are split by release date. Undated titles are not included. No live server, no automatic Git push. Run only one instance at a time. Append retains historical IDs; check TMDB/JustWatch terms before permanent retention or Git publication. Data provided by TMDB and JustWatch; not endorsed by TMDB. https://www.themoviedb.org/ https://www.justwatch.com/

## Live progress
Interactive stderr terminals show worker progress four times per second.
Use `--plain` for normal completion logs. Redirected output uses plain mode automatically.
Split queries display the current date segment, not a misleading overall percentage.
HTTP latency measures time to response headers; throughput is the average for the current catalog.
Keep your existing data directory and config when upgrading. No IMDb enrichment in this release.

## v3
Single shared dashboard; completed catalogs collapse into summary rows. Catalogs run alphabetically. Current request rate uses approximately one-second samples. The included config uses 35 requests/s; existing configs are not automatically changed. No HTTP cache or incremental scanning. Terminal must be wide and tall enough for the dashboard; wrapping is not handled.

## v4
Nord-inspired truecolor ANSI styling for interactive dashboards. Set NO_COLOR=1 for monochrome live output. Plain/systemd logs remain uncolored. No changes to API requests or configuration.

## v5
`go run . --list` lists configured catalog keys without API access.
`go run . --once --lists marvel` updates only Marvel; comma-separated keys select multiple catalogs. Unknown keys fail before API calls. Omit --lists to run all.
Lists may combine existing discover sources with collections (TMDB collection IDs), movies (movie IDs), and tv (series IDs). All use the same workers and limiter. Collection parts become movie entries. Explicit IDs are fetched individually. Replace removes entries no longer returned; failures leave the previous output intact. Marvel config is a starter, not a verified exhaustive catalog. IDs require live verification.
