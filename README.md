# Media catalog

Go 1.23+, `go mod tidy`, then `TMDB_API_TOKEN=... go run . --once`.
Output: data/netflix.json. Use `--config path/to/config.yaml` to select another config.
For a quick smoke test replace `regions: all` with `watch_region: DE` inside params (remove regions).
All regions are queried separately; large results are split by release date. Undated titles are not included. No live server, no automatic Git push. Run only one instance at a time. Append retains historical IDs; check TMDB/JustWatch terms before permanent retention or Git publication. Data provided by TMDB and JustWatch; not endorsed by TMDB. https://www.themoviedb.org/ https://www.justwatch.com/
