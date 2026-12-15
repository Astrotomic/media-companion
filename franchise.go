package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func selectLists(all map[string]List, selection string) (map[string]List, error) {
	out := map[string]List{}
	for _, raw := range strings.Split(selection, ",") {
		n := strings.TrimSpace(raw)
		l, ok := all[n]
		if !ok {
			return nil, fmt.Errorf("unknown catalog %q (use --list)", n)
		}
		out[n] = l
	}
	return out, nil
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
		emit(Item{strconv.Itoa(d.ID), typ, title})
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
