package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Item struct {
	ID    string `json:"tmdb_id"`
	Type  string `json:"media_type"`
	Title string `json:"title,omitempty"`
	IMDb string `json:"imdb_id,omitempty"`
}

func run(ctx context.Context, a API, c Config, root string, live bool) error {
	cache, err := loadIMDbCache(root)
	if err != nil { return err }
	if err := checkWritable(root); err != nil { return err }
	var regions struct {
		Results []struct {
			Code string `json:"iso_3166_1"`
		}
	}
	needRegions := false
	for _, l := range c.Lists {
		for _, s := range l.Sources {
			if s.Regions == "all" {
				needRegions = true
			}
		}
	}
	if needRegions {
		if e := a.get(ctx, "/watch/providers/regions", nil, &regions); e != nil {
			return e
		}
	}
	names := make([]string, 0, len(c.Lists))
	for name := range c.Lists {
		names = append(names, name)
	}
	sort.Strings(names)
	dashboard := &dashboard{live: live, total: len(names), start: time.Now()}
	defer func() {
		if dashboard.lines > 0 {
			dashboard.clear()
			if live {
				fmt.Fprintln(os.Stderr, strings.Join(dashboard.header(), "\n"))
			}
		}
	}()
	for _, name := range names {
		l := c.Lists[name]
		if l.Strategy != "append" && l.Strategy != "replace" {
			return fmt.Errorf("invalid strategy: %s", name)
		}
		path := filepath.Join(root, l.Output)
		items := map[string]Item{}
		key := func(i Item) string { return i.Type + ":" + i.ID }
		if l.Strategy == "append" || l.Strategy == "replace" {
			b, e := os.ReadFile(path)
			if e == nil {
				var old []Item
				if e = json.Unmarshal(b, &old); e != nil {
					return e
				}
				for _, i := range old {
					items[key(i)] = i
					if i.IMDb != "" { cache.put(i, &i.IMDb) }
				}
			} else if !os.IsNotExist(e) {
				return e
			}
		}
		before := len(items)
		if l.Strategy == "replace" {
			items = map[string]Item{}
		}
		var jobs []Job
		for _, s := range l.Sources {
			for _, t := range s.Types {
				if t != "movie" && t != "tv" {
					return fmt.Errorf("invalid type %s", t)
				}
				q := url.Values{}
				for k, v := range s.Params {
					q.Set(k, v)
				}
				q.Set("sort_by", "popularity.desc")
				if s.Regions == "all" {
					for _, r := range regions.Results {
						n := clone(q)
						n.Set("watch_region", r.Code)
						jobs = append(jobs, Job{typ: t, q: n})
					}
				} else {
					if q.Has("with_watch_providers") && !q.Has("watch_region") {
						return fmt.Errorf("watch_region required")
					}
					jobs = append(jobs, Job{typ: t, q: q})
				}
			}
		}
		for _, group := range []struct {
			typ string
			ids []int
		}{{"collection", l.Collections}, {"movie", l.Movies}, {"tv", l.TV}} {
			for _, id := range group.ids {
				if id <= 0 {
					return fmt.Errorf("invalid %s ID: %d", group.typ, id)
				}
				jobs = append(jobs, Job{typ: group.typ, id: id})
			}
		}
		if len(jobs) == 0 {
			return fmt.Errorf("no jobs for %s", name)
		}
		if !live {
			log.Printf("%s: %d queries, %d existing", name, len(jobs), before)
		}
		workCtx, cancel := context.WithCancel(ctx)
		ch := make(chan Job)
		var wg sync.WaitGroup
		var mu sync.Mutex
		var first error
		a.metrics = &metrics{}
		p := newProgress(name, c.Workers, len(jobs), before, live, a.metrics, dashboard)
		for w := 0; w < c.Workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for j := range ch {
					p.begin(w, j)
					e := a.execute(workCtx, j, time.Date(1870, 1, 1, 0, 0, 0, 0, time.UTC), time.Now().UTC().AddDate(2, 0, 0), func(i Item) { mu.Lock(); items[key(i)] = i; p.item(w, len(items)); mu.Unlock() }, func(page, total int, part string, split bool) { p.update(w, page, total, part, split) })
					mu.Lock()
					if e != nil && first == nil {
						first = e
						cancel()
					}
					p.finish(w, e)
					mu.Unlock()
				}
			}(w)
		}
	send:
		for _, j := range jobs {
			select {
			case ch <- j:
			case <-workCtx.Done():
				break send
			}
		}
		close(ch)
		wg.Wait()
		p.close()
		cancel()
		if first != nil {
			return first
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		out := make([]Item, 0, len(items))
		for _, i := range items {
			if id, ok := cache.get(i); ok && id != nil { i.IMDb = *id }
			out = append(out, i)
		}
		sort.Slice(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
		b, e := json.MarshalIndent(out, "", "  ")
		if e != nil {
			return e
		}
		b = append(b, '\n')
		if old, e := os.ReadFile(path); e == nil && string(old) == string(b) {
			dashboard.complete(p, before, len(out))
			continue
		}
		if e = os.MkdirAll(filepath.Dir(path), 0755); e != nil {
			return e
		}
		f, e := os.CreateTemp(filepath.Dir(path), ".catalog-*")
		if e != nil {
			return e
		}
		tmp := f.Name()
		e = f.Chmod(0644)
		if e == nil {
			_, e = f.Write(b)
		}
		if e == nil {
			e = f.Sync()
		}
		ce := f.Close()
		if e == nil {
			e = ce
		}
		if e == nil {
			e = os.Rename(tmp, path)
		}
		os.Remove(tmp)
		if e != nil {
			return e
		}
		dashboard.complete(p, before, len(out))
	}
	if err := saveIMDbCache(root, cache); err != nil { return err }
	dashboard.final()
	return nil
}
