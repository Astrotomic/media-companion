package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Source struct {
	Types   []string          `yaml:"types"`
	Regions string            `yaml:"regions"`
	Params  map[string]string `yaml:"params"`
}
type List struct {
	Output      string
	Strategy    string
	Sources     []Source
	Collections []int
	Movies      []int
	TV          []int `yaml:"tv"`
}
type Config struct {
	Workers           int
	RequestsPerSecond int `yaml:"requests_per_second"`
	Lists             map[string]List
}
type Item struct {
	ID    string `json:"tmdb_id"`
	Type  string `json:"media_type"`
	Title string `json:"title,omitempty"`
}
type Page struct {
	TotalPages int `json:"total_pages"`
	Results    []struct {
		ID    int
		Title string
		Name  string
	}
}
type API struct {
	client  *http.Client
	token   string
	tick    <-chan time.Time
	base    string
	metrics *metrics
}

func (a API) get(ctx context.Context, path string, q url.Values, out any) error {
	for attempt := 0; attempt < 7; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.tick:
		}
		req, e := http.NewRequestWithContext(ctx, "GET", a.base+path+"?"+q.Encode(), nil)
		if e != nil {
			return e
		}
		req.Header.Set("Authorization", "Bearer "+a.token)
		a.metrics.request()
		started := time.Now()
		r, e := a.client.Do(req)
		code := 0
		if r != nil {
			code = r.StatusCode
		}
		a.metrics.response(time.Since(started), code)
		delay := time.Duration(1<<attempt) * time.Second
		if e == nil {
			if r.StatusCode == 200 {
				e = json.NewDecoder(r.Body).Decode(out)
				r.Body.Close()
				return e
			}
			io.Copy(io.Discard, r.Body)
			r.Body.Close()
			if r.StatusCode != 429 && r.StatusCode < 500 {
				return fmt.Errorf("%s: HTTP %d", path, r.StatusCode)
			}
			if n, err := strconv.Atoi(r.Header.Get("Retry-After")); err == nil && n > 0 {
				delay = time.Duration(n) * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
			a.metrics.retry()
		}
	}
	return fmt.Errorf("retry exhausted: %s", path)
}
func clone(q url.Values) url.Values {
	n := url.Values{}
	for k, v := range q {
		n[k] = append([]string(nil), v...)
	}
	return n
}
func (a API) scan(ctx context.Context, typ string, q url.Values, lo, hi time.Time, emit func(Item), report func(int, int, string, bool)) error {
	q = clone(q)
	prefix := "primary_release_date"
	if typ == "tv" {
		prefix = "first_air_date"
	}
	q.Set(prefix+".gte", lo.Format("2006-01-02"))
	q.Set(prefix+".lte", hi.Format("2006-01-02"))
	q.Set("page", "1")
	var p Page
	if e := a.get(ctx, "/discover/"+typ, q, &p); e != nil {
		return e
	}
	part := lo.Format("2006-01-02") + ".." + hi.Format("2006-01-02")
	if p.TotalPages > 500 {
		report(0, 0, part, true)
		days := int(hi.Sub(lo).Hours() / 24)
		if days == 0 {
			return fmt.Errorf("over 500 pages on %s", lo)
		}
		mid := lo.AddDate(0, 0, days/2)
		if e := a.scan(ctx, typ, q, lo, mid, emit, report); e != nil {
			return e
		}
		return a.scan(ctx, typ, q, mid.AddDate(0, 0, 1), hi, emit, report)
	}
	total := p.TotalPages
	report(0, total, part, false)
	for i := 1; i <= total; i++ {
		if i > 1 {
			q.Set("page", strconv.Itoa(i))
			p = Page{}
			if e := a.get(ctx, "/discover/"+typ, q, &p); e != nil {
				return e
			}
		}
		for _, r := range p.Results {
			if r.ID <= 0 {
				continue
			}
			title := r.Title
			if title == "" {
				title = r.Name
			}
			emit(Item{strconv.Itoa(r.ID), typ, title})
		}
		report(i, total, part, false)
	}
	return nil
}

type Job struct {
	typ string
	q   url.Values
	id  int
}

func run(ctx context.Context, a API, c Config, root string, live bool) error {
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
	dashboard.final()
	return nil
}
func main() {
	once := flag.Bool("once", false, "run once")
	config := flag.String("config", "config.yaml", "YAML config")
	plain := flag.Bool("plain", false, "disable live terminal display")
	selected := flag.String("lists", "", "comma-separated catalog names (default all)")
	listNames := flag.Bool("list", false, "print available catalog names")
	flag.Parse()
	if !*once && !*listNames {
		log.Fatal("use --once")
	}
	token := strings.TrimSpace(os.Getenv("TMDB_API_TOKEN"))

	b, e := os.ReadFile(*config)
	if e != nil {
		log.Fatal(e)
	}
	var c Config
	d := yaml.NewDecoder(strings.NewReader(string(b)))
	d.KnownFields(true)
	if e = d.Decode(&c); e != nil {
		log.Fatal(e)
	}
	if c.Workers < 1 || c.Workers > 64 || c.RequestsPerSecond < 1 || c.RequestsPerSecond > 40 || len(c.Lists) == 0 {
		log.Fatal("invalid workers, requests_per_second or lists")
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
	if e = run(ctx, a, c, filepath.Dir(*config), live); e != nil {
		log.Fatal(e)
	}
}
