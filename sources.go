package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

type Page struct {
	TotalPages int `json:"total_pages"`
	Results    []struct {
		ID    int
		Title string
		Name  string
	}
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
			emit(Item{ID: strconv.Itoa(r.ID), Type: typ, Title: title})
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

type detail struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Name  string `json:"name"`
}

func (a API) execute(ctx context.Context, j Job, lo, hi time.Time, emit func(Item), report func(int, int, string, bool)) error {
	if j.id == 0 {
		return a.scan(ctx, j.typ, j.q, lo, hi, emit, report)
	}
	path := fmt.Sprintf("/%s/%d", j.typ, j.id)
	report(0, 1, "", false)
	add := func(d detail, typ string) error {
		if d.ID <= 0 {
			return fmt.Errorf("%s: invalid result ID", path)
		}
		title := d.Title
		if title == "" {
			title = d.Name
		}
		emit(Item{ID: strconv.Itoa(d.ID), Type: typ, Title: title})
		return nil
	}
	if j.typ == "collection" {
		var result struct {
			ID    int
			Parts []detail
		}
		if e := a.get(ctx, path, nil, &result); e != nil {
			return e
		}
		if result.ID != j.id {
			return fmt.Errorf("%s: unexpected collection ID", path)
		}
		for _, d := range result.Parts {
			if e := add(d, "movie"); e != nil {
				return e
			}
		}
	} else {
		var d detail
		if e := a.get(ctx, path, nil, &d); e != nil {
			return e
		}
		if d.ID != j.id {
			return fmt.Errorf("%s: unexpected ID", path)
		}
		if e := add(d, j.typ); e != nil {
			return e
		}
	}
	report(1, 1, "", false)
	return nil
}
