//go:build ignore

// Run "make schema" to refresh the checked-in editor schema.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"log"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/Oschangkai/peekabell/internal/search"
)

type schema = map[string]any

const schemaFile = "config.schema.json"

func ref(name string) schema { return schema{"$ref": "#/definitions/" + name} }

// Export only public option labels. Parent IDs and query codes stay private.
func catalog() schema {
	groups := catalogGroups()
	defs := schema{}
	for _, field := range []string{"region", "section", "school", "shopping", "metro", "station", "kind", "exclude", "notice", "fitment", "other", "option", "priceadd", "shape"} {
		names := map[string]bool{}
		for key, options := range groups {
			if !strings.HasPrefix(key, field+"\x00") {
				continue
			}
			for label := range options {
				names[label] = true
				if field == "option" {
					names[strings.TrimPrefix(label, "有")] = true
				}
			}
		}
		if len(names) == 0 {
			log.Fatalf("missing catalog field %s", field)
		}
		choice := schema{"type": "string", "enum": slices.Sorted(maps.Keys(names))}
		if field == "option" {
			// The parser also accepts custom amenity names for local matching.
			choice = schema{"anyOf": []schema{choice, {"type": "string", "minLength": 1}}}
		}
		defs["catalog_"+field] = choice
	}
	defs["catalog_stations"] = dependentOptions(groups, "metro", "line", map[string]string{"code": "station"})
	defs["catalog_locations"] = dependentOptions(groups, "region", "region", map[string]string{"sections": "section", "business": "shopping", "school": "school"})
	return defs
}

// A filter may inherit its region from a search. Until the parent is known,
// suggest every label and let the application validate the combined rules.
func dependentOptions(groups map[string]map[string]string, parent, key string, children map[string]string) schema {
	parents := groups[parent+"\x00"]
	var rules []schema
	for _, name := range append(slices.Sorted(maps.Keys(parents)), "") {
		test := schema{"required": []string{key}, "properties": schema{key: schema{"const": name}}}
		if name == "" {
			test = schema{"not": schema{"required": []string{key}}}
		}
		props := schema{}
		for child, field := range children {
			choice := ref("catalog_" + field)
			if name != "" {
				names := slices.Sorted(maps.Keys(groups[field+"\x00"+parents[name]]))
				if len(names) == 0 {
					continue
				}
				choice = schema{"enum": names}
			}
			if child == "code" || child == "sections" {
				choice = schema{"items": choice}
			}
			props[child] = choice
		}
		if key == "region" {
			props = schema{"location": schema{"properties": props}}
		}
		rules = append(rules, schema{"if": test, "then": schema{"properties": props}})
	}
	return schema{"allOf": rules}
}

func shape(t reflect.Type) schema {
	switch t.Kind() {
	case reflect.Pointer:
		return shape(t.Elem())
	case reflect.String:
		return schema{"type": "string"}
	case reflect.Bool:
		return schema{"type": "boolean"}
	case reflect.Int, reflect.Int64:
		return schema{"type": "integer"}
	case reflect.Slice:
		return schema{"type": "array", "items": shape(t.Elem())}
	case reflect.Map:
		return schema{"type": "object", "additionalProperties": shape(t.Elem())}
	case reflect.Struct:
		props := schema{}
		for f := range t.Fields() {
			tag, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if !f.IsExported() || tag == "-" {
				continue
			}
			if tag == "" {
				tag = strings.ToLower(f.Name)
			}
			if f.Type == reflect.TypeFor[search.PreferenceOptions]() {
				list := annotate(tag, shape(reflect.TypeFor[[]string]()))
				pair := schema{"type": "object", "additionalProperties": false,
					"properties": schema{"include": list, "exclude": list},
					"anyOf":      []schema{{"required": []string{"include"}, "properties": schema{"include": schema{"minItems": 1}}}, {"required": []string{"exclude"}, "properties": schema{"exclude": schema{"minItems": 1}}}},
				}
				props[tag] = schema{"oneOf": []schema{list, pair}, "description": "A list means include. Exclude highlights confirmed absence only. Neither filters listings."}
				continue
			}
			child := shape(f.Type)
			if slices.Contains(strings.Split(opts, ","), "inline") {
				maps.Copy(props, child["properties"].(schema))
				continue
			}
			// Nested exclude lists take their options from the parent field.
			if tag == "exclude" && (t == reflect.TypeFor[search.Required]() || t == reflect.TypeFor[search.Selection]()) {
				props[tag] = child
				continue
			}
			props[tag] = annotate(tag, child)
		}
		obj := schema{"type": "object", "properties": props, "additionalProperties": false}
		if props["region"] != nil {
			obj["allOf"] = []schema{ref("catalog_locations")}
		}
		return obj
	default:
		log.Fatalf("unsupported YAML type %v", t)
	}
	return nil
}

// Only constraints not expressed by Go's YAML types belong here.
func annotate(key string, s schema) schema {
	switch key {
	case "database", "timezone":
		s["minLength"] = 1
	case "schedule":
		s["default"] = search.DefaultSchedule
		s["description"] = "Five-field cron expression or the default interval."
	case "format":
		s["enum"] = search.Formats
		s["default"] = search.DefaultFormat
	case "notify_on_first_scan":
		s["default"] = search.DefaultNotifyOnFirstScan
	case "initial_scan":
		s["enum"] = []string{"notify", "baseline"}
		s["description"] = "Legacy setting. Prefer notify_on_first_scan."
	case "search":
		s["minItems"] = 1
	case "filters":
		if s["properties"] != nil {
			return schema{"oneOf": []schema{{"type": "array", "items": schema{"type": "string"}}, s}, "description": "Filter names, or an all_of / any_of combination."}
		}
	case "preferences":
		if s["type"] == "array" {
			s["description"] = "Names of preference groups. Highlights never exclude a listing."
		} else {
			s["additionalProperties"].(schema)["minProperties"] = 1
		}
	case "strict_search":
		s["description"] = "Send supported mandatory conditions to the search service."
	case "merge_search":
		s["description"] = "Merge compatible queries within this search."
	case "min", "max", "minimum_lease_months":
		s["minimum"] = 0
	case "distance":
		s["enum"] = search.MRTDistances
		s["default"] = search.DefaultMRTDistance
	case "mrt":
		s["allOf"] = []schema{ref("catalog_stations")}
	case "region", "line":
		field := map[string]string{"region": "region", "line": "metro"}[key]
		return ref("catalog_" + field)
	case "kinds", "notice", "fitment", "exclude", "rent_includes":
		field := map[string]string{"kinds": "kind", "notice": "notice", "fitment": "fitment", "exclude": "exclude", "rent_includes": "priceadd"}[key]
		if key == "kinds" {
			s["maxItems"] = 1
		}
		s["items"] = ref("catalog_" + field)
	case "features", "facilities", "building_type", "poster":
		var option schema
		switch key {
		case "features":
			option = ref("catalog_other")
		case "facilities":
			option = ref("catalog_option")
		case "building_type":
			option = ref("catalog_shape")
		case "poster":
			option = schema{"type": "string", "enum": search.Posters}
		}
		if s["type"] == "array" {
			s["items"] = option
			break
		}
		for name, list := range s["properties"].(schema) {
			if key == "features" && name == "exclude" {
				continue
			}
			list.(schema)["items"] = option
		}
	}
	return s
}

func main() {
	check := flag.Bool("check", false, "check without updating the tracked file")
	structure := flag.Bool("structure-only", false, "use published catalog names in public PR checks")
	flag.Parse()
	doc := shape(reflect.TypeFor[search.FileConfig]())
	doc["$schema"] = "http://json-schema.org/draft-07/schema#"
	doc["title"] = "Peekabell configuration"
	doc["$comment"] = "Generated by make schema. Do not edit by hand."
	doc["required"] = []string{"database", "timezone", "search"}
	doc["not"] = schema{"required": []string{"initial_scan", "notify_on_first_scan"}}
	var current []byte
	if *check {
		var err error
		current, err = os.ReadFile(schemaFile)
		if err != nil {
			log.Fatal(err)
		}
	}
	if *structure {
		if !*check {
			log.Fatal("-structure-only requires -check")
		}
		var published struct{ Definitions schema }
		if err := json.Unmarshal(current, &published); err != nil {
			log.Fatal(err)
		}
		doc["definitions"] = published.Definitions
	} else {
		doc["definitions"] = catalog()
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	data = append(data, '\n')
	if *check {
		if !bytes.Equal(data, bytes.ReplaceAll(current, []byte("\r\n"), []byte("\n"))) {
			log.Fatal("config.schema.json is stale; run make schema and commit the result")
		}
		return
	}
	if err = os.WriteFile(schemaFile, data, 0644); err != nil {
		log.Fatal(err)
	}
}
