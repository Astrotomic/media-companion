package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

type slot struct {
	label, part                 string
	page, total, titles, splits int
	start                       time.Time
	active                      bool
}
type progress struct {
	mu                          sync.Mutex
	name                        string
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
	if !p.live {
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
	lines := []string{fmt.Sprintf("Media Catalog | %s | %d/%d workers | %d unique", p.name, active, len(p.slots), p.unique), fmt.Sprintf("[%s] %d/%d queries | %d failed", bar(p.done, p.total, 28), p.done, p.total, p.failed), ""}
	for i, s := range p.slots {
		if !s.active {
			lines = append(lines, fmt.Sprintf("%02d idle", i+1))
			continue
		}
		detail := "discovering"
		if s.total > 0 {
			detail = fmt.Sprintf("[%s] %d/%d", bar(s.page, s.total, 18), s.page, s.total)
		}
		if s.splits > 0 {
			detail += " segment " + s.part
		}
		lines = append(lines, fmt.Sprintf("%02d %s %s | %d titles | %s", i+1, s.label, detail, s.titles, time.Since(s.start).Round(time.Second)))
	}
	lines = append(lines, "", fmt.Sprintf("HTTP %d | %.1f req/s now | %.1f req/s avg | retries %d | 429 %d | latency %s | elapsed %s", r, p.currentRate, float64(r)/time.Since(p.start).Seconds(), re, lim, avg.Round(time.Millisecond), time.Since(p.start).Round(time.Second)), "Recently completed:")
	for i := 0; i < len(p.recent); i += 2 {
		line := p.recent[i]
		if i+1 < len(p.recent) {
			line += " | " + p.recent[i+1]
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
	total, lines int
	start        time.Time
	rows         []summary
}

func (d *dashboard) header() []string {
	lines := []string{fmt.Sprintf("Media Catalog | %d/%d catalogs complete | elapsed %s", len(d.rows), d.total, time.Since(d.start).Round(time.Second)), "", fmt.Sprintf("%-14s %9s %9s %9s %10s %10s", "PROVIDER", "EXISTING", "TOTAL", "DELTA", "REQUESTS", "DURATION")}
	for _, r := range d.rows {
		lines = append(lines, fmt.Sprintf("%-14s %9d %9d %+9d %10d %10s", r.name, r.before, r.after, r.after-r.before, r.requests, r.elapsed.Round(time.Second)))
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
	lines = append(lines, fmt.Sprintf("%-14s %9d %9d %+9d %10d %10s", "TOTAL", b, a, a-b, n, time.Since(d.start).Round(time.Second)), fmt.Sprintf("Completed | retries %d | 429 %d", re, lim))
	d.draw(lines)
	d.lines = 0
}
