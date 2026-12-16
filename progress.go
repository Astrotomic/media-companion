package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

// Nord-inspired ANSI truecolor; NO_COLOR keeps the live layout monochrome.
func paint(code, value string) string {
	if _, disabled := os.LookupEnv("NO_COLOR"); disabled {
		return value
	}
	return "\x1b[" + code + "m" + value + "\x1b[0m"
}
func muted(s string) string  { return paint("38;2;123;136;161", s) }
func blue(s string) string   { return paint("38;2;129;161;193", s) }
func cyan(s string) string   { return paint("1;38;2;136;192;208", s) }
func green(s string) string  { return paint("38;2;163;190;140", s) }
func yellow(s string) string { return paint("38;2;235;203;139", s) }
func red(s string) string    { return paint("38;2;191;97;106", s) }
func count(n int, label string, warning bool) string {
	v := fmt.Sprintf("%s %d", label, n)
	if n == 0 {
		return muted(v)
	}
	if warning {
		return yellow(v)
	}
	return red(v)
}
func styledBar(n, d, w int) string {
	b := bar(n, d, w)
	filled := strings.Count(b, "#")
	return muted("[") + blue(strings.Repeat("━", filled)) + muted(strings.Repeat("─", w-filled)+"]")
}
func styledRecent(s string) string {
	if strings.HasPrefix(s, "OK ") {
		return green("OK") + muted(s[2:])
	}
	if strings.HasPrefix(s, "ERR ") {
		return red("ERR") + muted(s[3:])
	}
	return muted(s)
}

type slot struct {
	label, part                 string
	page, total, titles, splits int
	start                       time.Time
	active                      bool
}
type progress struct {
	mu                          sync.Mutex
	name                        string
	imdb bool
	cached, negative, entries int
	slots                       []slot
	total, done, unique, failed int
	recent                      []string
	start                       time.Time
	live                        bool
	dashboard                   *dashboard
	lastSample                  time.Time
	lastRequests                int
	currentRate                 float64
	stop                        chan struct{}
	ended                       chan struct{}
	metrics                     *metrics
}
type metrics struct {
	mu                                    sync.Mutex
	requests, retries, limited, responses int
	latency                               time.Duration
}

func (m *metrics) request() { m.mu.Lock(); m.requests++; m.mu.Unlock() }
func (m *metrics) response(d time.Duration, code int) {
	m.mu.Lock()
	m.responses++
	m.latency += d
	if code == 429 {
		m.limited++
	}
	m.mu.Unlock()
}
func (m *metrics) retry() { m.mu.Lock(); m.retries++; m.mu.Unlock() }
func label(j Job) string {
	if j.id != 0 {
		return fmt.Sprintf("ALL %-10s #%d", j.typ, j.id)
	}
	region := j.q.Get("watch_region")
	if region == "" {
		region = "ALL"
	}
	source := "discover"
	for _, k := range []string{"with_watch_providers", "with_networks", "with_companies"} {
		if j.q.Has(k) {
			source = strings.TrimPrefix(k, "with_")
			break
		}
	}
	return fmt.Sprintf("%-3s %-5s %s", region, j.typ, source)
}
func newProgress(name string, n, total, unique int, live bool, m *metrics, d *dashboard) *progress {
	p := &progress{name: name, slots: make([]slot, n), total: total, unique: unique, start: time.Now(), live: live, stop: make(chan struct{}), ended: make(chan struct{}), metrics: m, dashboard: d, lastSample: time.Now()}
	go func() {
		defer close(p.ended)
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-t.C:
				if p.live {
					p.render()
				}
			}
		}
	}()
	return p
}
func (p *progress) begin(w int, j Job) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slots[w] = slot{label: label(j), start: time.Now(), active: true}
}
func (p *progress) update(w, page, total int, part string, split bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &p.slots[w]
	s.page = page
	s.total = total
	s.part = part
	if split {
		s.splits++
	}
}
func (p *progress) item(w, unique int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slots[w].titles++
	p.unique = unique
}
func (p *progress) finish(w int, e error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &p.slots[w]
	status := "OK"
	if e != nil {
		status = "ERR"
		p.failed++
	} else {
		p.done++
	}
	msg := fmt.Sprintf("%s %s (%d titles, %s)", status, s.label, s.titles, time.Since(s.start).Round(time.Second))
	p.recent = append(p.recent, msg)
	if len(p.recent) > 8 {
		p.recent = p.recent[1:]
	}
	s.active = false
	if !p.live && (!p.imdb || (p.done+p.failed)%1000 == 0) {
		log.Printf("%s: %d/%d queries, %d unique | %s", p.name, p.done, p.total, p.unique, msg)
	}
}
func bar(n, d, width int) string {
	v := 0
	if d > 0 {
		v = n * width / d
	}
	if v > width {
		v = width
	}
	return strings.Repeat("#", v) + strings.Repeat("-", width-v)
}
func (p *progress) render() {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.metrics
	m.mu.Lock()
	r, re, lim, resp, lat := m.requests, m.retries, m.limited, m.responses, m.latency
	m.mu.Unlock()
	avg := time.Duration(0)
	if resp > 0 {
		avg = lat / time.Duration(resp)
	}
	active := 0
	for _, s := range p.slots {
		if s.active {
			active++
		}
	}
	now := time.Now()
	if dt := now.Sub(p.lastSample).Seconds(); dt >= 1 {
		p.currentRate = float64(r-p.lastRequests) / dt
		p.lastRequests = r
		p.lastSample = now
	}
	lines := []string{cyan(strings.ToUpper(p.name)) + muted(fmt.Sprintf(" | %d/%d workers | ", active, len(p.slots))) + cyan(fmt.Sprintf("%d unique", p.unique)), styledBar(p.done, p.total, 28) + fmt.Sprintf(" %d/%d queries", p.done, p.total) + muted(" | ") + count(p.failed, "failed", false), ""}
	if p.imdb {
		lines[0] = cyan(strings.ToUpper(p.name)) + muted(fmt.Sprintf(" | %d/%d workers | ", active, len(p.slots))) + green(fmt.Sprintf("%d/%d IMDb IDs", p.unique,p.entries))
		lines[1] = styledBar(p.done+p.failed,p.total,28)+fmt.Sprintf(" %d/%d lookups | %d cached | %d no IMDb | %d failed",p.done+p.failed,p.total,p.cached,p.negative,p.failed)
	}
	for i, s := range p.slots {
		id := muted(fmt.Sprintf("%02d ", i+1))
		if !s.active {
			lines = append(lines, id+muted("idle"))
			continue
		}
		detail := blue("discovering")
		if p.imdb { detail = blue("external IDs") }
		if s.total > 0 {
			detail = styledBar(s.page, s.total, 18) + fmt.Sprintf(" %d/%d", s.page, s.total)
		}
		if s.splits > 0 {
			detail += muted(" segment " + s.part)
		}
		fields := strings.Fields(s.label)
		job := cyan(fmt.Sprintf("%-3s", fields[0])) + muted(fmt.Sprintf(" %-5s %-15s", fields[1], fields[2]))
		lines = append(lines, id+job+" "+detail+muted(" | ")+fmt.Sprintf("%d titles", s.titles)+muted(fmt.Sprintf(" | %s", time.Since(s.start).Round(time.Second))))
	}
	sep := muted(" | ")
	lines = append(lines, "", muted(fmt.Sprintf("HTTP %d", r))+sep+green(fmt.Sprintf("%.1f req/s now", p.currentRate))+sep+muted(fmt.Sprintf("%.1f req/s avg", float64(r)/time.Since(p.start).Seconds()))+sep+count(re, "retries", true)+sep+count(lim, "429", true)+sep+muted(fmt.Sprintf("latency %s | elapsed %s", avg.Round(time.Millisecond), time.Since(p.start).Round(time.Second))), muted("RECENTLY COMPLETED"))
	for i := 0; i < len(p.recent); i += 2 {
		line := styledRecent(p.recent[i])
		if i+1 < len(p.recent) {
			line += sep + styledRecent(p.recent[i+1])
		}
		lines = append(lines, line)
	}

	p.dashboard.draw(append(p.dashboard.header(), lines...))
}
func (p *progress) close() {
	close(p.stop)
	<-p.ended
	p.dashboard.clear()
	if p.live {
		p.dashboard.draw(p.dashboard.header())
	}
}

type summary struct {
	name                                      string
	before, after, requests, retries, limited int
	elapsed                                   time.Duration
}
type dashboard struct {
	live         bool
	imdb bool
	total, lines int
	start        time.Time
	rows         []summary
}

func (d *dashboard) header() []string {
	lines := []string{cyan("Media Catalog") + muted(" | ") + green(fmt.Sprintf("%d/%d catalogs complete", len(d.rows), d.total)) + muted(fmt.Sprintf(" | elapsed %s", time.Since(d.start).Round(time.Second))), styledBar(len(d.rows), d.total, 28), "", muted(fmt.Sprintf("%-14s %9s %9s %9s %10s %10s", "CATALOG", "EXISTING", "TOTAL", "DELTA", "REQUESTS", "DURATION"))}
	if d.imdb { lines[0] = strings.Replace(lines[0],"Media Catalog","IMDb Enrichment",1); lines[3] = muted(fmt.Sprintf("%-14s %9s %9s %9s %10s %10s","CATALOG","EXISTING","IMDb IDs","DELTA","REQUESTS","DURATION")) }
	for _, r := range d.rows {
		delta := muted(fmt.Sprintf("%+9d", r.after-r.before))
		if r.after > r.before {
			delta = green(fmt.Sprintf("%+9d", r.after-r.before))
		} else if r.after < r.before {
			delta = yellow(fmt.Sprintf("%+9d", r.after-r.before))
		}
		lines = append(lines, green(fmt.Sprintf("%-14s", r.name))+muted(fmt.Sprintf(" %9d", r.before))+fmt.Sprintf(" %9d ", r.after)+delta+muted(fmt.Sprintf(" %10d %10s", r.requests, r.elapsed.Round(time.Second))))
	}

	return append(lines, "")
}
func (d *dashboard) clear() {
	if d.live && d.lines > 0 {
		fmt.Fprintf(os.Stderr, "\033[%dA\r\033[J", d.lines)
		d.lines = 0
	}
}
func (d *dashboard) draw(lines []string) {
	if !d.live {
		return
	}
	d.clear()
	fmt.Fprint(os.Stderr, strings.Join(lines, "\n"), "\n")
	d.lines = len(lines)
}
func (d *dashboard) complete(p *progress, before, after int) {
	m := p.metrics
	r := summary{p.name, before, after, m.requests, m.retries, m.limited, time.Since(p.start)}
	d.rows = append(d.rows, r)
	if d.live {
		d.draw(d.header())
	} else {
		log.Printf("%s: %d -> %d | HTTP %d | retries %d | 429 %d | elapsed %s", r.name, before, after, r.requests, r.retries, r.limited, r.elapsed.Round(time.Second))
	}
}
func (d *dashboard) final() {
	if !d.live {
		return
	}
	var b, a, n, re, lim int
	for _, r := range d.rows {
		b += r.before
		a += r.after
		n += r.requests
		re += r.retries
		lim += r.limited
	}
	lines := d.header()
	lines = append(lines, fmt.Sprintf("%-14s %9d %9d %+9d %10d %10s", "TOTAL", b, a, a-b, n, time.Since(d.start).Round(time.Second)), green("Completed")+muted(" | ")+count(re, "retries", true)+muted(" | ")+count(lim, "429", true))
	d.draw(lines)
	d.lines = 0
}
