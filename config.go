package main

import (
	"fmt"
	"os"
	"strings"
	"gopkg.in/yaml.v3"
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

func loadConfig(path string) (Config, error) {
	var c Config
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	d := yaml.NewDecoder(strings.NewReader(string(b)))
	d.KnownFields(true)
	if e = d.Decode(&c); e != nil {
		return c, e
	}
	if c.Workers < 1 || c.Workers > 64 || c.RequestsPerSecond < 1 || c.RequestsPerSecond > 40 || len(c.Lists) == 0 {
		return c, fmt.Errorf("invalid workers, requests_per_second or lists")
	}
	return c, nil
}
