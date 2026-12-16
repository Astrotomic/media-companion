package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

func main() {
	once := flag.Bool("once", false, "run once")
	config := flag.String("config", "config.yaml", "YAML config")
	plain := flag.Bool("plain", false, "disable live terminal display")
	selected := flag.String("lists", "", "comma-separated catalog names (default all)")
	listNames := flag.Bool("list", false, "print available catalog names")
	enrich := flag.Bool("enrich-imdb", false, "enrich existing catalogs with IMDb IDs")
	refresh := flag.Bool("refresh-missing-imdb", false, "retry cached missing IMDb IDs during enrichment")
	flag.Parse()
	if (*once && *enrich) || (*refresh && !*enrich) { log.Fatal("use --once or --enrich-imdb; --refresh-missing-imdb requires enrichment") }
	if !*once && !*listNames && !*enrich {
		log.Fatal("use --once or --enrich-imdb")
	}
	token := strings.TrimSpace(os.Getenv("TMDB_API_TOKEN"))

	c, e := loadConfig(*config)
	if e != nil {
		log.Fatal(e)
	}
	if *listNames {
		names := make([]string, 0, len(c.Lists))
		for n := range c.Lists {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Println(n)
		}
		return
	}
	if *selected != "" {
		c.Lists, e = selectLists(c.Lists, *selected)
		if e != nil {
			log.Fatal(e)
		}
	}
	if token == "" {
		log.Fatal("TMDB_API_TOKEN required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tick := time.NewTicker(time.Second / time.Duration(c.RequestsPerSecond))
	defer tick.Stop()
	a := API{&http.Client{Timeout: 45 * time.Second}, token, tick.C, "https://api.themoviedb.org/3", &metrics{}}
	st, _ := os.Stderr.Stat()
	live := !*plain && st != nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && os.Getenv("TERM") != ""
	if *enrich { e = enrichIMDb(ctx, a, c, filepath.Dir(*config), *refresh, live) } else { e = run(ctx, a, c, filepath.Dir(*config), live) }
	if e != nil {
		log.Fatal(e)
	}
}
