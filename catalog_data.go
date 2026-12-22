//go:build ignore

// Shared by the catalog and editor schema generators.
package main

import (
	"log"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

func read(file string, dest any) {
	data, err := os.ReadFile("spec/data/" + file + ".yaml")
	if err != nil {
		log.Fatal(err)
	}
	if err = yaml.Unmarshal(data, dest); err != nil {
		log.Fatalf("%s: %v", file, err)
	}
}

func catalogGroups() map[string]map[string]string {
	groups := map[string]map[string]string{}
	add := func(field, parent, name, code string) {
		key := field + "\x00" + parent
		if groups[key] == nil {
			groups[key] = map[string]string{}
		}
		if old, ok := groups[key][name]; ok && old != code {
			log.Fatalf("%s %s: conflicting codes %q and %q", field, name, old, code)
		}
		groups[key][name] = code
	}
	var filters map[string]struct{ Options map[string]string }
	read("filters", &filters)
	for field, f := range filters {
		for name, code := range f.Options {
			add(field, "", name, code)
		}
	}
	for _, s := range []struct{ file, parent, child, items string }{
		{"sections", "region", "section", "sections"},
		{"schools", "region", "school", "schools"},
		{"shopping", "region", "shopping", "shopping"},
		{"metro", "metro", "station", "stations"},
	} {
		var parents map[string]map[string]yaml.Node
		read(s.file, &parents)
		for name, g := range parents {
			id := g["id"].Value
			items := g[s.items]
			if id == "" || items.Kind != yaml.MappingNode {
				log.Fatalf("%s: invalid group %s", s.file, name)
			}
			add(s.parent, "", name, id)
			for i := 0; i < len(items.Content); i += 2 {
				child, v := items.Content[i].Value, items.Content[i+1]
				codes := []string{v.Value}
				if v.Kind == yaml.SequenceNode {
					if err := v.Decode(&codes); err != nil {
						log.Fatal(err)
					}
				}
				if len(codes) == 0 {
					log.Fatalf("%s: missing code", child)
				}
				for _, code := range codes {
					if code == "" || strings.Contains(code, ",") {
						log.Fatalf("%s: invalid code %q", child, code)
					}
				}
				add(s.child, id, child, strings.Join(codes, ","))
			}
		}
	}
	return groups
}
