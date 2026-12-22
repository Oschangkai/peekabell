package search

import (
	"regexp"
	"strconv"
	"strings"
)

var digits = regexp.MustCompile("^[0-9]+$")

func IsDigits(s string) bool { return digits.MatchString(s) }

type Summary struct {
	Region, Section, Address, Community string
	Kind, Layout, Area, Floor, Building string
	Poster, Updated, Views, Transit     string
	Tags                                []string
}

type Detail struct {
	Info                 map[string]string
	CompleteTags         bool
	Provided, Missing    []string
	Description, Company string
	Lat, Lng             float64
}

type Listing struct {
	Evaluation     *Evaluation
	ID, Title, URL string
	Rent           int
	Summary
	Detail
	Photos         []string
	HasAlbum       bool
	Seen, DetailAt int64
}

func First(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type Facts struct {
	Evaluation *Evaluation `json:"evaluation,omitempty"`
	Rooms      float64     `json:"rooms,omitempty"`
	Bathrooms  float64     `json:"bathrooms,omitempty"`
	Ping       float64     `json:"ping,omitempty"`
	Floor      float64     `json:"floor,omitempty"`
	Top        float64     `json:"top_floor,omitempty"`
	Lease      int         `json:"minimum_lease_months,omitempty"`
	Poster     string      `json:"poster,omitempty"`
	Building   string      `json:"building_type,omitempty"`
	Tags       []string    `json:"tags,omitempty"`
	Facilities []string    `json:"facilities,omitempty"`
	Missing    []string    `json:"missing_facilities,omitempty"`
}

var roomRE = regexp.MustCompile(`(\d+)房`)
var bathRE = regexp.MustCompile(`(\d+)衛`)
var areaRE = regexp.MustCompile(`^(\d+(?:\.\d+)?)`)
var floorRE = regexp.MustCompile(`^(\d+)[F樓]`)
var topRE = regexp.MustCompile(`/\s*(\d+)[F樓]`)
var leaseRE = regexp.MustCompile(`^(\d+)(年|個月|月)$`)

func num(re *regexp.Regexp, s string) float64 {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	return n
}

func (l Listing) Facts() Facts {
	f := Facts{Rooms: num(roomRE, l.Layout), Bathrooms: num(bathRE, l.Layout), Ping: num(areaRE, l.Area), Floor: num(floorRE, l.Floor), Top: num(topRE, l.Floor), Building: First(l.Building, l.Info["型態"])}
	for _, v := range []string{"屋主", "代理人", "仲介"} {
		if strings.HasPrefix(l.Poster, v) {
			f.Poster = v
		}
	}
	t := l.Info["最短租期"]
	f.Lease = map[string]int{"一年": 12, "半年": 6, "兩年": 24, "二年": 24, "一個月": 1, "三個月": 3, "六個月": 6}[t]
	if m := leaseRE.FindStringSubmatch(t); m != nil {
		f.Lease, _ = strconv.Atoi(m[1])
		if m[2] == "年" {
			f.Lease *= 12
		}
	}
	f.Tags = l.Tags
	f.Facilities = equipment(l.Provided)
	f.Missing = equipment(l.Missing)
	return f
}
